package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestDecodeBotProfileImageInput(t *testing.T) {
	pngBytes := testPNGBytes(t)
	b64 := base64.StdEncoding.EncodeToString(pngBytes)

	t.Run("empty", func(t *testing.T) {
		data, ctype, err := decodeBotProfileImageInput("")
		require.NoError(t, err)
		require.Nil(t, data)
		require.Empty(t, ctype)
	})

	t.Run("bare base64", func(t *testing.T) {
		data, ctype, err := decodeBotProfileImageInput(b64)
		require.NoError(t, err)
		require.Equal(t, pngBytes, data)
		require.Equal(t, botProfileImagePNG, ctype)
	})

	t.Run("data url", func(t *testing.T) {
		data, ctype, err := decodeBotProfileImageInput("data:image/png;base64," + b64)
		require.NoError(t, err)
		require.Equal(t, pngBytes, data)
		require.Equal(t, botProfileImagePNG, ctype)
	})

	t.Run("rejects gif", func(t *testing.T) {
		_, _, err := decodeBotProfileImageInput("data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
		require.ErrorContains(t, err, "PNG or JPEG")
	})

	t.Run("rejects oversized", func(t *testing.T) {
		huge := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF}, (maxBotProfileImageBytes/3)+10)
		_, _, err := decodeBotProfileImageInput(base64.StdEncoding.EncodeToString(huge))
		require.ErrorContains(t, err, "at most")
	})
}

func TestSubmitBotRequest_StoresProfileImage(t *testing.T) {
	api := &plugintest.API{}
	stubNamesFree(api)
	stubPendingLists(api)
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin, ApprovalTeam: "appteam", AllowBotTokenRequests: true})

	pngBytes := testPNGBytes(t)
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer", Roles: "system_user"}, nil)
	api.On("KVSet", mock.Anything, mock.Anything).Return(nil)
	api.On("GetTeamByName", "appteam").Return(&model.Team{Id: "appteam-id", DisplayName: "App Team"}, nil)
	stubApprovalTeamRecord(api)
	api.On("GetChannelByName", "appteam-id", "mattermost-bot-requests", true).
		Return(&model.Channel{Type: model.ChannelTypePrivate, CreatorId: "bot-user-id", Id: "bots-ch"}, nil)
	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "approval-1"}, nil)
	api.On("GetDirectChannel", "u_req", "bot-user-id").Return(&model.Channel{Id: "dm-ch"}, nil)
	api.On("GetConfig").Return(&model.Config{
		ServiceSettings: model.ServiceSettings{SiteURL: model.NewPointer("https://mm.example")},
	}).Maybe()

	stubBotHome(api)
	msg, err := p.submitBotRequest("u_req", declared(botRequestInput{
		Username: "icon-bot", DisplayName: "Icon Bot",
		ProfileImage: "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	}))
	require.NoError(t, err)
	require.Contains(t, msg, "submitted for approval")

	api.AssertCalled(t, "KVSet", mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, kvBotRequestIconPrefix)
	}), pngBytes)
}

func TestBotApprovalAttachment_SetsThumbURL(t *testing.T) {
	api := &plugintest.API{}
	stubBotHome(api)
	api.On("GetConfig").Return(&model.Config{
		ServiceSettings: model.ServiceSettings{SiteURL: model.NewPointer("https://mm.example")},
	})
	api.On("GetUser", mock.Anything).Return(&model.User{Id: "sec1", Username: "sec"}, nil).Maybe()
	p := newTestPlugin(api)
	req := homeBotApproval()
	req.ID = "abcdefghijklmnopqrstuvwxyz"
	req.HasProfileImage = true
	req.Username = "iconbot"
	req.DisplayName = "Icon Bot"

	att := p.botApprovalAttachment(req, &model.User{Id: "u_req", Username: "reqer"})
	require.NotNil(t, att)
	require.Contains(t, att.ThumbURL, routeBotRequestIcon+"/"+req.ID)
	require.Empty(t, att.ImageURL, "use ThumbURL for a small avatar-style preview")
	for _, f := range att.Fields {
		require.NotEqual(t, "Profile image", f.Title, "thumb is the preview; no redundant field")
	}
}

func TestHandleBotRequestIcon_ServesForRequester(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	reqID := "abcdefghijklmnopqrstuvwxyz"
	pngBytes := testPNGBytes(t)
	req := &botRequest{
		ID: reqID, RequesterID: "u_req", Username: "iconbot", HasProfileImage: true,
	}
	raw, err := json.Marshal(req)
	require.NoError(t, err)

	api.On("KVGet", kvBotRequestPrefix+reqID).Return(raw, nil)
	api.On("KVGet", botProfileImageKVKey(reqID)).Return(pngBytes, nil)

	r := httptest.NewRequest(http.MethodGet, routeBotRequestIcon+"/"+reqID, nil)
	r.Header.Set(headerUserID, "u_req")
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))
	require.Equal(t, pngBytes, w.Body.Bytes())
}

func TestHandleBotRequestIcon_ForbiddenForStranger(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin})
	reqID := "abcdefghijklmnopqrstuvwxyz"
	req := &botRequest{
		ID: reqID, RequesterID: "u_req", Username: "iconbot", HasProfileImage: true,
	}
	raw, err := json.Marshal(req)
	require.NoError(t, err)

	api.On("KVGet", kvBotRequestPrefix+reqID).Return(raw, nil)
	api.On("GetUser", "u_stranger").Return(&model.User{Id: "u_stranger", Username: "stranger", Roles: "system_user"}, nil)

	r := httptest.NewRequest(http.MethodGet, routeBotRequestIcon+"/"+reqID, nil)
	r.Header.Set(headerUserID, "u_stranger")
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestHandleBotRequestIcon_MissingUserHeader401(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	reqID := "abcdefghijklmnopqrstuvwxyz"

	r := httptest.NewRequest(http.MethodGet, routeBotRequestIcon+"/"+reqID, nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusUnauthorized, w.Code)
	api.AssertNotCalled(t, "KVGet", mock.Anything)
}

func TestApplyBotProfileImage(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	pngBytes := testPNGBytes(t)
	reqID := "abcdefghijklmnopqrstuvwxyz"

	api.On("KVGet", botProfileImageKVKey(reqID)).Return(pngBytes, nil)
	api.On("SetProfileImage", "bot-user", pngBytes).Return(nil)
	api.On("KVDelete", botProfileImageKVKey(reqID)).Return(nil)

	p.applyBotProfileImage(reqID, "bot-user")
}
