package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// Per-group manage-slot claim. Same shape as transfer_claim: the slot stays
// owned while a ticket is mid-fulfill (record deleted) or mid-restore, and
// only a lease expiry allows takeover of a missing record.
//
// Value encoding: requestID|phase|leaseAt

const (
	managePhaseHeld       = "held"
	managePhaseFulfilling = "fulfilling"
	managePhaseRestoring  = "restoring"

	// Manage fulfill is at most securityPoolMaxMembers nominee API calls
	// (add/remove). Ten minutes covers that without renewing mid-loop; a
	// crashed approver does not block the group for an hour.
	manageFulfillWindow   = 10 * time.Minute
	manageClaimCASRetries = 5
)

var (
	errManageClaimLost       = errors.New("another manage ticket took over the group claim")
	errManageFulfillInFlight = errors.New("this manage request is already being carried out")
)

type manageClaim struct {
	requestID string
	phase     string
	leaseAt   int64
}

func (c manageClaim) encode() []byte {
	phase := c.phase
	if phase == "" {
		phase = managePhaseHeld
	}
	return []byte(strings.Join([]string{
		c.requestID,
		phase,
		strconv.FormatInt(c.leaseAt, 10),
	}, "|"))
}

func (c manageClaim) leaseExpired(now int64) bool {
	return now-c.leaseAt >= manageFulfillWindow.Milliseconds()
}

// parseManageClaim reads a claim. Bare request IDs (pre-lease writes) are
// held with leaseAt=0 so a missing record can be taken over after deploy.
func parseManageClaim(raw []byte) manageClaim {
	parts := strings.Split(strings.TrimSpace(string(raw)), "|")
	claim := manageClaim{requestID: strings.TrimSpace(parts[0]), phase: managePhaseHeld}
	if len(parts) > 1 {
		if phase := strings.TrimSpace(parts[1]); phase != "" {
			claim.phase = phase
		}
	}
	if len(parts) > 2 {
		claim.leaseAt, _ = strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
	}
	return claim
}

func (p *Plugin) updateManageClaim(groupID, requestID string, fn func(*manageClaim) error) error {
	key := kvUserGroupManageClaimPrefix + groupID
	for range manageClaimCASRetries {
		raw, appErr := p.API.KVGet(key)
		if appErr != nil {
			return errors.Wrap(appErr, "failed to read user group manage claim")
		}
		claim := parseManageClaim(raw)
		if claim.requestID != requestID {
			return errManageClaimLost
		}
		next := claim
		if err := fn(&next); err != nil {
			return err
		}
		ok, casErr := p.API.KVCompareAndSet(key, raw, next.encode())
		if casErr != nil {
			return errors.Wrap(casErr, "failed to update user group manage claim")
		}
		if ok {
			return nil
		}
	}
	return errors.New("could not update the user group manage claim; try again")
}

// beginManageFulfill moves the claim into fulfilling before claimRecord
// deletes the request row, so the slot stays protected during fulfillment.
func (p *Plugin) beginManageFulfill(groupID, requestID string) (created bool, claimBytes []byte, err error) {
	key := kvUserGroupManageClaimPrefix + groupID
	fresh := manageClaim{
		requestID: requestID, phase: managePhaseFulfilling, leaseAt: model.GetMillis(),
	}.encode()
	ok, appErr := p.API.KVCompareAndSet(key, nil, fresh)
	if appErr != nil {
		return false, nil, errors.Wrap(appErr, "failed to update user group manage claim")
	}
	if ok {
		return true, fresh, nil
	}
	var written []byte
	err = p.updateManageClaim(groupID, requestID, func(c *manageClaim) error {
		if c.phase == managePhaseFulfilling || c.phase == managePhaseRestoring {
			if !c.leaseExpired(model.GetMillis()) {
				return errManageFulfillInFlight
			}
		}
		c.phase = managePhaseFulfilling
		c.leaseAt = model.GetMillis()
		written = c.encode()
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	return false, written, nil
}

func (p *Plugin) undoManageFulfill(groupID, requestID string, created bool, claimBytes []byte) {
	if len(claimBytes) == 0 {
		return
	}
	key := kvUserGroupManageClaimPrefix + groupID
	if created {
		ok, _ := p.API.KVCompareAndSet(key, claimBytes, nil)
		if !ok {
			p.API.LogWarn("could not clear a manage claim invented for a lost record claim",
				"group_id", groupID, "request_id", requestID)
		}
		return
	}
	if err := p.updateManageClaim(groupID, requestID, func(c *manageClaim) error {
		c.phase = managePhaseHeld
		c.leaseAt = model.GetMillis()
		return nil
	}); err != nil {
		p.API.LogWarn("could not return manage claim to held after undo; lease expiry will free the slot",
			"group_id", groupID, "request_id", requestID, "error", err.Error())
	}
}

// restoreManageAfterFulfillFailure puts the request back and holds the slot
// in restoring until the write lands, then returns the claim to held.
func (p *Plugin) restoreManageAfterFulfillFailure(req *userGroupManageRequest) error {
	err := p.updateManageClaim(req.GroupID, req.ID, func(c *manageClaim) error {
		c.phase = managePhaseRestoring
		c.leaseAt = model.GetMillis()
		return nil
	})
	if err != nil {
		return err
	}
	if storeErr := p.storeUserGroupManageRequest(req); storeErr != nil {
		return storeErr
	}
	if holdErr := p.updateManageClaim(req.GroupID, req.ID, func(c *manageClaim) error {
		c.phase = managePhaseHeld
		c.leaseAt = model.GetMillis()
		return nil
	}); holdErr != nil {
		// Request is pending again; claim stays restoring until the lease
		// ages out so other approvals still see the in-flight refusal.
		p.API.LogWarn("restored manage request but could not return claim to held; lease expiry will free the slot",
			"group_id", req.GroupID, "request_id", req.ID, "error", holdErr.Error())
	}
	return nil
}
