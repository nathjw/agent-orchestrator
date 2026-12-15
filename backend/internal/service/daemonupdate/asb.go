package daemonupdate

import (
	"context"

	"github.com/google/uuid"
	"golang.org/x/mod/semver"
)

// HostMessage is exclusive to the local ASB coordinator. The host publishes
// its verified selection and stages it before it asks for the switch fence.
type HostMessage struct {
	HostID      string `json:"hostId"`
	Action      string `json:"action"`
	Feed        *Feed  `json:"feed,omitempty"`
	Transaction string `json:"transaction,omitempty"`
	Tag         string `json:"tag,omitempty"`
	Result      string `json:"result,omitempty"`
}

func (s *Service) Host(ctx context.Context, m HostMessage) error {
	if m.HostID != s.cfg.HostID || s.cfg.Mode != ASB {
		return ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	switch m.Action {
	case "poll":
		return nil
	case "check-failed":
		if st.pending() {
			return ErrConflict
		}
		st.CheckFailedAt, st.CheckQueued = s.cfg.Now().UnixMilli(), false
		st.CheckError = "ASB release check failed. Check GitHub access and release metadata on the ASB host."
		st.Offered = Offer{}
		return s.save(ctx, st, "", "")
	case "publish", "apply":
		if st.pending() {
			return ErrConflict
		}
		var offer Offer
		if m.Feed != nil {
			selected, err := m.Feed.selectTarget(m.Feed.Tag)
			if err != nil {
				return ErrInvalid
			}
			if semver.Compare(selected.Tag, st.Current) > 0 {
				offer = selected
			}
		}
		st.CheckFailedAt, st.CheckQueued = 0, false
		st.Offered, st.CheckedAt, st.CheckError = offer, s.cfg.Now().UnixMilli(), ""
		// The local CLI supplies the same verified feed as a scheduled
		// check. Bind its explicit request atomically to this selection.
		if m.Action == "apply" {
			if offer.Tag == "" {
				return ErrConflict
			}
			st.begin(uuid.NewString(), false, s.cfg.Now())
		}
		if err := s.save(ctx, st, "", ""); err != nil {
			return err
		}
		s.notify()
		return nil
	case "claim", "result":
		if m.Transaction == "" || m.Transaction != st.Transaction || m.Tag == "" {
			return ErrConflict
		}
		if m.Action == "result" && !st.pending() && m.Tag == st.LastTag && m.Result == st.LastResult {
			return nil
		}
		if !st.pending() || m.Tag != st.Offered.Tag {
			return ErrConflict
		}
		if m.Action == "claim" {
			if st.Phase == "switching" {
				return ErrConflict
			}
			return s.claimLocked(ctx)
		}
		switch m.Result {
		case "ready":
			current := s.cfg.Installed
			if st.Phase != "switching" || current.Tag != m.Tag || current.Commit != st.Offered.Commit || current.Schema != st.Offered.Schema {
				return ErrConflict
			}
		case "recovery-required":
			if st.Phase == "switching" {
				return s.requireRecoveryLocked(ctx)
			}
		case "failed", "interrupted", "rolled-back":
			if st.Phase == "switching" && s.cfg.Installed != st.Previous {
				return ErrConflict
			}
		default:
			return ErrInvalid
		}
		return s.finishLocked(ctx, m.Result)
	default:
		return ErrInvalid
	}
}
