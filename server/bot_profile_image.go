package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvBotRequestIconPrefix = "bot_request_icon_"
	// maxBotProfileImageBytes caps decoded PNG/JPEG payloads. Client should
	// resize before upload; this is a hard server guard.
	maxBotProfileImageBytes = 512 << 10
	// maxBotSubmitBodyBytes covers JSON with a base64 profile image.
	maxBotSubmitBodyBytes = 900 << 10
)

// botProfileImageContentType is the sniffed image type after validation.
type botProfileImageContentType string

const (
	botProfileImagePNG  botProfileImageContentType = "image/png"
	botProfileImageJPEG botProfileImageContentType = "image/jpeg"
)

func botProfileImageKVKey(requestID string) string {
	return kvBotRequestIconPrefix + requestID
}

// decodeBotProfileImageInput accepts a raw data URL or bare base64 payload,
// validates PNG/JPEG magic + decode, and returns the raw bytes + content type.
func decodeBotProfileImageInput(raw string) ([]byte, botProfileImageContentType, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", nil
	}
	payload := raw
	if strings.HasPrefix(strings.ToLower(raw), "data:") {
		comma := strings.IndexByte(raw, ',')
		if comma < 0 {
			return nil, "", errors.New("Profile image must be a PNG or JPEG file.")
		}
		meta := strings.ToLower(raw[:comma])
		if !strings.Contains(meta, "image/png") && !strings.Contains(meta, "image/jpeg") && !strings.Contains(meta, "image/jpg") {
			return nil, "", errors.New("Profile image must be a PNG or JPEG file.")
		}
		payload = raw[comma+1:]
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		// Some browsers emit URL-safe base64 in data URLs.
		data, err = base64.RawStdEncoding.DecodeString(payload)
		if err != nil {
			return nil, "", errors.New("Profile image could not be read. Try another PNG or JPEG.")
		}
	}
	return validateBotProfileImageBytes(data)
}

// validateBotProfileImageBytes checks size, magic bytes, and that image.Decode
// accepts the payload as PNG or JPEG.
func validateBotProfileImageBytes(data []byte) ([]byte, botProfileImageContentType, error) {
	if len(data) == 0 {
		return nil, "", nil
	}
	if len(data) > maxBotProfileImageBytes {
		return nil, "", errors.Errorf("Profile image must be at most %d KB.", maxBotProfileImageBytes/1024)
	}
	if _, ok := sniffBotProfileImage(data); !ok {
		return nil, "", errors.New("Profile image must be a PNG or JPEG file.")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", errors.New("Profile image could not be decoded. Try another PNG or JPEG.")
	}
	var ctype botProfileImageContentType
	switch format {
	case "png":
		ctype = botProfileImagePNG
	case "jpeg":
		ctype = botProfileImageJPEG
	default:
		return nil, "", errors.New("Profile image must be a PNG or JPEG file.")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return nil, "", errors.New("Profile image dimensions must be between 1×1 and 2048×2048.")
	}
	// Full decode catches truncated files DecodeConfig can miss.
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return nil, "", errors.New("Profile image could not be decoded. Try another PNG or JPEG.")
	}
	return data, ctype, nil
}

func sniffBotProfileImage(data []byte) (botProfileImageContentType, bool) {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}):
		return botProfileImagePNG, true
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return botProfileImageJPEG, true
	default:
		return "", false
	}
}

func (p *Plugin) storeBotProfileImage(requestID string, data []byte) error {
	if requestID == "" || len(data) == 0 {
		return nil
	}
	if appErr := p.API.KVSet(botProfileImageKVKey(requestID), data); appErr != nil {
		return errors.Wrap(appErr, "failed to store bot profile image")
	}
	return nil
}

func (p *Plugin) loadBotProfileImage(requestID string) ([]byte, error) {
	if requestID == "" {
		return nil, nil
	}
	data, appErr := p.API.KVGet(botProfileImageKVKey(requestID))
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to load bot profile image")
	}
	return data, nil
}

func (p *Plugin) deleteBotProfileImage(requestID string) {
	if requestID == "" {
		return
	}
	if appErr := p.API.KVDelete(botProfileImageKVKey(requestID)); appErr != nil {
		p.API.LogWarn("failed to delete bot profile image", "request_id", requestID, "error", appErr.Error())
	}
}

// applyBotProfileImage sets the bot avatar from the pending request icon, then
// deletes the stored bytes. Failures are non-fatal (bot still works).
func (p *Plugin) applyBotProfileImage(requestID, botUserID string) {
	if requestID == "" || botUserID == "" {
		return
	}
	// Always clear staged bytes once approval created the bot, even if load fails.
	defer p.deleteBotProfileImage(requestID)
	data, err := p.loadBotProfileImage(requestID)
	if err != nil {
		p.API.LogWarn("failed to load bot profile image for approve", "request_id", requestID, "error", err.Error())
		return
	}
	if len(data) == 0 {
		return
	}
	if appErr := p.API.SetProfileImage(botUserID, data); appErr != nil {
		p.API.LogWarn("failed to set requested bot profile image", "bot_user_id", botUserID, "error", appErr.Error())
	}
}

func (p *Plugin) botProfileImageURL(requestID string) string {
	base := strings.TrimRight(p.siteURL(), "/")
	if base == "" || requestID == "" {
		return ""
	}
	return fmt.Sprintf("%s/plugins/%s%s/%s", base, manifest.Id, routeBotRequestIcon, requestID)
}

// circularBotProfilePNG center-crops to a square and masks outside a circle to
// transparent so approval-card ThumbURL matches Mattermost's circular avatars.
// Stored bytes stay rectangular for SetProfileImage.
func circularBotProfilePNG(data []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "decode profile image")
	}
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	side := width
	if height < side {
		side = height
	}
	if side < 1 {
		return nil, errors.New("profile image has no pixels")
	}
	originX := bounds.Min.X + (width-side)/2
	originY := bounds.Min.Y + (height-side)/2
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	radius := float64(side) / 2
	cx := float64(side-1) / 2
	cy := float64(side-1) / 2
	r2 := radius * radius
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			if dx*dx+dy*dy > r2 {
				continue
			}
			r, g, b, a := src.At(originX+x, originY+y).RGBA()
			out.SetRGBA(x, y, color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, errors.Wrap(err, "encode circular profile image")
	}
	return buf.Bytes(), nil
}

// handleBotRequestIcon serves the pending bot profile image for the requester
// or an eligible two-step / System Admin approver (used by approval-card ThumbURL).
func (p *Plugin) handleBotRequestIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	requestID := strings.TrimPrefix(r.URL.Path, routeBotRequestIcon+"/")
	if !model.IsValidId(requestID) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	req, _, err := p.loadBotRequest(requestID)
	if err != nil || req == nil || !req.HasProfileImage {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if !p.canViewBotProfileImage(userID, req) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	data, loadErr := p.loadBotProfileImage(requestID)
	if loadErr != nil || len(data) == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if _, ok := sniffBotProfileImage(data); !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	circular, circErr := circularBotProfilePNG(data)
	if circErr != nil || len(circular) == 0 {
		p.API.LogWarn("failed to circularize bot profile image for card", "request_id", requestID, "error", fmt.Sprint(circErr))
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", string(botProfileImagePNG))
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.WriteHeader(http.StatusOK)
	// circular is PNG bytes we just encoded; not HTML.
	// #nosec G705 -- binary image response with fixed image/png Content-Type
	_, _ = w.Write(circular)
}

func (p *Plugin) canViewBotProfileImage(userID string, req *botRequest) bool {
	if userID == "" || req == nil {
		return false
	}
	if userID == req.RequesterID {
		return true
	}
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil {
		return false
	}
	if user.IsSystemAdmin() {
		return true
	}
	canSec, canSys := p.twoStepPools(user, "bot profile image")
	return canSec || canSys
}
