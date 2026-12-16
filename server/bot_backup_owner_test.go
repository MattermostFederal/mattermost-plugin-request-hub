package main

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/require"
)

func TestCheckBotBackupOwner_Optional(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	require.NoError(t, p.checkBotBackupOwner("u_req", "", ""))
	require.NoError(t, p.checkBackupOwnerOnTeam("", "team1"))

	api.On("GetUser", testBackupOwnerID).Return(&model.User{Id: testBackupOwnerID, Username: "backup"}, nil)
	require.NoError(t, p.checkBotBackupOwner("u_req", "", testBackupOwnerID))
}
