package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	// kvBotProfileImagePrefix stores the full PNG/JPEG used for SetProfileImage.
	// Must not share a HasPrefix with kvBotRequestPrefix ("bot_request_").
	kvBotProfileImagePrefix = "bot_icon_req_"
	// kvBotProfileThumbPrefix stores a small circular PNG for card ThumbURL.
	kvBotProfileThumbPrefix = "bot_icon_thumb_"
	// kvBotRequestIconPrefixLegacy is the pre-collision-fix key. Kept for
	// load/delete of in-flight requests submitted before the rename.
	kvBotRequestIconPrefixLegacy = "bot_request_icon_"

	// maxBotProfileImageBytes caps decoded PNG/JPEG payloads. Client should
	// resize before upload; this is a hard server guard.
	maxBotProfileImageBytes = 512 << 10
	// maxBotSubmitBodyBytes covers JSON with a base64 profile image.
	maxBotSubmitBodyBytes = 900 << 10
	// botProfileThumbEdge is the side length of the precomputed circular thumb.
	botProfileThumbEdge = 256
)

// botProfileImageContentType is the sniffed image type after validation.
type botProfileImageContentType string

const (
	botProfileImagePNG  botProfileImageContentType = "image/png"
	botProfileImageJPEG botProfileImageContentType = "image/jpeg"
)

func botProfileImageKVKey(requestID string) string {
	return kvBotProfileImagePrefix + requestID
}

func botProfileThumbKVKey(requestID string) string {
	return kvBotProfileThumbPrefix + requestID
}

func botProfileImageLegacyKVKey(requestID string) string {
	return kvBotRequestIconPrefixLegacy + requestID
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
		// Some browsers emit URL-safe or unpadded base64 in data URLs.
		data, err = base64.RawURLEncoding.DecodeString(payload)
		if err != nil {
			data, err = base64.URLEncoding.DecodeString(payload)
		}
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(payload)
		}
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
	thumb, err := circularBotProfilePNG(data, botProfileThumbEdge)
	if err != nil {
		return errors.Wrap(err, "failed to build bot profile thumb")
	}
	if appErr := p.API.KVSet(botProfileImageKVKey(requestID), data); appErr != nil {
		return errors.Wrap(appErr, "failed to store bot profile image")
	}
	if appErr := p.API.KVSet(botProfileThumbKVKey(requestID), thumb); appErr != nil {
		_ = p.API.KVDelete(botProfileImageKVKey(requestID))
		return errors.Wrap(appErr, "failed to store bot profile thumb")
	}
	// Drop any legacy key left from an earlier attempt on this ID.
	_ = p.API.KVDelete(botProfileImageLegacyKVKey(requestID))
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
	if len(data) > 0 {
		return data, nil
	}
	// In-flight requests submitted before the prefix rename.
	legacy, legacyErr := p.API.KVGet(botProfileImageLegacyKVKey(requestID))
	if legacyErr != nil {
		return nil, errors.Wrap(legacyErr, "failed to load legacy bot profile image")
	}
	return legacy, nil
}

func (p *Plugin) loadBotProfileThumb(requestID string) ([]byte, error) {
	if requestID == "" {
		return nil, nil
	}
	data, appErr := p.API.KVGet(botProfileThumbKVKey(requestID))
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to load bot profile thumb")
	}
	if len(data) > 0 {
		return data, nil
	}
	// One-time migration: build and store a thumb from the full image.
	full, err := p.loadBotProfileImage(requestID)
	if err != nil || len(full) == 0 {
		return full, err
	}
	thumb, circErr := circularBotProfilePNG(full, botProfileThumbEdge)
	if circErr != nil {
		return nil, circErr
	}
	if setErr := p.API.KVSet(botProfileThumbKVKey(requestID), thumb); setErr != nil {
		p.API.LogWarn("failed to cache bot profile thumb", "request_id", requestID, "error", setErr.Error())
	}
	return thumb, nil
}

func (p *Plugin) deleteBotProfileImage(requestID string) {
	if requestID == "" {
		return
	}
	for _, key := range []string{
		botProfileImageKVKey(requestID),
		botProfileThumbKVKey(requestID),
		botProfileImageLegacyKVKey(requestID),
	} {
		if appErr := p.API.KVDelete(key); appErr != nil {
			p.API.LogWarn("failed to delete bot profile image key", "key", key, "request_id", requestID, "error", appErr.Error())
		}
	}
}

// applyBotProfileImage sets the bot avatar from the pending request icon, then
// deletes the stored bytes. Returns an error when SetProfileImage fails so
// callers can surface it in partialErrors.
func (p *Plugin) applyBotProfileImage(requestID, botUserID string) error {
	if requestID == "" || botUserID == "" {
		return nil
	}
	// Always clear staged bytes once approval created the bot, even if load fails.
	defer p.deleteBotProfileImage(requestID)
	data, err := p.loadBotProfileImage(requestID)
	if err != nil {
		p.API.LogWarn("failed to load bot profile image for approve", "request_id", requestID, "error", err.Error())
		return errors.Wrap(err, "could not load the requested bot profile image")
	}
	if len(data) == 0 {
		return nil
	}
	if appErr := p.API.SetProfileImage(botUserID, data); appErr != nil {
		p.API.LogWarn("failed to set requested bot profile image", "bot_user_id", botUserID, "error", appErr.Error())
		return errors.Errorf("could not apply the bot profile image: %s", appErr.Error())
	}
	return nil
}

func (p *Plugin) botProfileImageURL(requestID string) string {
	base := strings.TrimRight(p.siteURL(), "/")
	if base == "" || requestID == "" {
		return ""
	}
	return fmt.Sprintf("%s/plugins/%s%s/%s", base, manifest.Id, routeBotRequestIcon, requestID)
}

// circularBotProfilePNG center-crops to a square, optionally downscales to
// maxEdge, and masks outside a circle to transparent so approval-card ThumbURL
// matches Mattermost's circular avatars.
func circularBotProfilePNG(data []byte, maxEdge int) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "decode profile image")
	}
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	side := min(width, height)
	if side < 1 {
		return nil, errors.New("profile image has no pixels")
	}
	originX := bounds.Min.X + (width-side)/2
	originY := bounds.Min.Y + (height-side)/2
	cropped := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(cropped, cropped.Bounds(), src, image.Pt(originX, originY), draw.Src)

	outSide := side
	if maxEdge > 0 && side > maxEdge {
		outSide = maxEdge
	}
	squared := cropped
	if outSide != side {
		squared = image.NewRGBA(image.Rect(0, 0, outSide, outSide))
		// Nearest-neighbor scale — fine for small card thumbs.
		for y := range outSide {
			for x := range outSide {
				sx := x * side / outSide
				sy := y * side / outSide
				squared.Set(x, y, cropped.At(sx, sy))
			}
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, outSide, outSide))
	radius := float64(outSide) / 2
	cx := float64(outSide-1) / 2
	cy := float64(outSide-1) / 2
	r2 := radius * radius
	for y := range outSide {
		for x := range outSide {
			dx := float64(x) - cx
			dy := float64(y) - cy
			if dx*dx+dy*dy > r2 {
				continue
			}
			out.Set(x, y, squared.At(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, errors.Wrap(err, "encode circular profile image")
	}
	return buf.Bytes(), nil
}

// handleBotRequestIcon serves the pending bot profile thumb for the requester
// or an eligible two-step / System Admin approver (approval-card ThumbURL).
func (p *Plugin) handleBotRequestIcon(w http.ResponseWriter, r *http.Request) {
	notFound := func() {
		http.Error(w, "not found", http.StatusNotFound)
	}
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
		notFound()
		return
	}
	req, _, err := p.loadBotRequest(requestID)
	if err != nil {
		p.API.LogWarn("failed to load bot request for icon", "request_id", requestID, "error", err.Error())
		notFound()
		return
	}
	// Always 404 for missing/unauthorized so existence of request IDs is not leaked.
	if req == nil || !req.HasProfileImage || !p.canViewBotProfileImage(userID, req) {
		notFound()
		return
	}
	data, loadErr := p.loadBotProfileThumb(requestID)
	if loadErr != nil {
		p.API.LogWarn("failed to load bot profile thumb", "request_id", requestID, "error", loadErr.Error())
		notFound()
		return
	}
	if len(data) == 0 {
		notFound()
		return
	}
	if _, ok := sniffBotProfileImage(data); !ok {
		notFound()
		return
	}
	w.Header().Set("Content-Type", string(botProfileImagePNG))
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.WriteHeader(http.StatusOK)
	// data is PNG bytes validated on upload / rebuild; not HTML.
	// #nosec G705 -- binary image response with fixed image/png Content-Type
	_, _ = w.Write(data)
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
