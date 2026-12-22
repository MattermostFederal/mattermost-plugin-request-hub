package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestParseManageClaim_LegacyBareID(t *testing.T) {
	c := parseManageClaim([]byte("req-old"))
	require.Equal(t, "req-old", c.requestID)
	require.Equal(t, managePhaseHeld, c.phase)
	require.Zero(t, c.leaseAt)
	require.True(t, c.leaseExpired(model.GetMillis()))
}

func TestClaimUserGroupManageSlot_BlocksLiveLeaseWithoutRecord(t *testing.T) {
	api := &plugintest.API{}
	stubLogLevels(api)
	p := newTestPlugin(api)
	groupID := model.NewId()
	key := kvUserGroupManageClaimPrefix + groupID
	held := manageClaim{requestID: "req-a", phase: managePhaseFulfilling, leaseAt: model.GetMillis()}.encode()

	api.On("KVCompareAndSet", key, []byte(nil), mock.Anything).Return(false, nil).Once()
	api.On("KVGet", key).Return(held, nil).Once()
	api.On("KVGet", kvUserGroupManageRequestPrefix+"req-a").Return(nil, nil).Once()

	err := p.claimUserGroupManageSlot(groupID, "req-b")
	require.Error(t, err)
	require.Contains(t, err.Error(), "already a pending update")
}

func TestClaimUserGroupManageSlot_TakesExpiredTicketWithRecord(t *testing.T) {
	api := &plugintest.API{}
	stubLogLevels(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{expiryDays: 1})
	groupID := model.NewId()
	key := kvUserGroupManageClaimPrefix + groupID
	held := manageClaim{requestID: "req-a", phase: managePhaseHeld, leaseAt: model.GetMillis()}.encode()
	expiredAt := model.GetMillis() - int64(2*24*time.Hour/time.Millisecond)
	raw, _ := json.Marshal(userGroupManageRequest{
		ID: "req-a", GroupID: groupID, CreatedAt: expiredAt,
	})
	var wrote manageClaim

	api.On("KVCompareAndSet", key, []byte(nil), mock.Anything).Return(false, nil).Once()
	api.On("KVGet", key).Return(held, nil).Once()
	api.On("KVGet", kvUserGroupManageRequestPrefix+"req-a").Return(raw, nil).Once()
	api.On("KVGet", kvOpenRequestIndex).Return(nil, nil).Maybe()
	api.On("KVList", mock.Anything, mock.Anything).Return([]string{}, nil).Maybe()
	api.On("KVCompareAndSet", key, held, mock.Anything).Run(func(args mock.Arguments) {
		wrote = parseManageClaim(args.Get(2).([]byte))
	}).Return(true, nil).Once()

	err := p.claimUserGroupManageSlot(groupID, "req-b")
	require.NoError(t, err)
	require.Equal(t, "req-b", wrote.requestID)
}

// An expired holder record must not replace a live fulfill/restore lease —
// approve can still be mid-claimRecord after the ticket ages out.
func TestClaimUserGroupManageSlot_BlocksLiveFulfillWithExpiredRecord(t *testing.T) {
	api := &plugintest.API{}
	stubLogLevels(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{expiryDays: 1})
	groupID := model.NewId()
	key := kvUserGroupManageClaimPrefix + groupID
	fulfilling := manageClaim{requestID: "req-a", phase: managePhaseFulfilling, leaseAt: model.GetMillis()}.encode()
	expiredAt := model.GetMillis() - int64(2*24*time.Hour/time.Millisecond)
	raw, _ := json.Marshal(userGroupManageRequest{
		ID: "req-a", GroupID: groupID, CreatedAt: expiredAt,
	})

	api.On("KVCompareAndSet", key, []byte(nil), mock.Anything).Return(false, nil).Once()
	api.On("KVGet", key).Return(fulfilling, nil).Once()
	api.On("KVGet", kvUserGroupManageRequestPrefix+"req-a").Return(raw, nil).Once()

	err := p.claimUserGroupManageSlot(groupID, "req-b")
	require.Error(t, err)
	require.Contains(t, err.Error(), "already a pending update")
	api.AssertNotCalled(t, "KVCompareAndSet", key, fulfilling, mock.Anything)
}

func TestClaimUserGroupManageSlot_TakesExpiredLeaseWithoutRecord(t *testing.T) {
	api := &plugintest.API{}
	stubLogLevels(api)
	p := newTestPlugin(api)
	groupID := model.NewId()
	key := kvUserGroupManageClaimPrefix + groupID
	stale := manageClaim{
		requestID: "req-a", phase: managePhaseFulfilling,
		leaseAt: model.GetMillis() - manageFulfillWindow.Milliseconds() - int64(time.Minute/time.Millisecond),
	}.encode()
	var wrote manageClaim

	api.On("KVCompareAndSet", key, []byte(nil), mock.Anything).Return(false, nil).Once()
	api.On("KVGet", key).Return(stale, nil).Once()
	api.On("KVGet", kvUserGroupManageRequestPrefix+"req-a").Return(nil, nil).Once()
	api.On("KVGet", kvOpenRequestIndex).Return(nil, nil).Maybe()
	api.On("KVList", mock.Anything, mock.Anything).Return([]string{}, nil).Maybe()
	api.On("KVCompareAndSet", key, stale, mock.Anything).Run(func(args mock.Arguments) {
		wrote = parseManageClaim(args.Get(2).([]byte))
	}).Return(true, nil).Once()

	err := p.claimUserGroupManageSlot(groupID, "req-b")
	require.NoError(t, err)
	require.Equal(t, "req-b", wrote.requestID)
	require.Equal(t, managePhaseHeld, wrote.phase)
}
