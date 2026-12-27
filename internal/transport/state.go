package transport

import "github.com/cplieger/arrapi/v4"

// State is the client's knowledge of the server. It is immutable: every change stores
// a new one. Det != nil implies Det.Epoch == Epoch and Det.Identity.AppVersion ==
// AppVersion, so the store that advances the epoch also drops the detection.
type State struct {
	Det        *Detection // the detection drawn in this epoch; nil until one is
	AppVersion string     // the last version an answer named; "" before the first
	Path       string     // that call's path as its errors carry it, never a redirect target's
	Epoch      uint64     // advanced by every answer that names another version than the State before it, and by MarkUnknown
}

// Detection is one completed detection, usable only while State.Epoch equals its Epoch.
type Detection struct {
	Identity     Identity // App and the status answer's full X-Application-Version
	API          arrapi.API
	Version      string // status "version" in its presentation form; display only
	InstanceName string // status "instanceName" in its presentation form; display only
	Epoch        uint64
	Deprecated   bool
}

// ProbeRun tags the probes of one detection run. Only the run's own sequential probes
// write it.
type ProbeRun struct {
	identity Identity
	epoch    uint64
	anchored bool
}

// NewProbeRun returns an unanchored run: its first identified answer anchors it.
func NewProbeRun() *ProbeRun { return &ProbeRun{} }

// AnchoredRun returns a run anchored at d's Identity and epoch, for reads judged as
// probes on a detection that already exists.
func AnchoredRun(d *Detection) *ProbeRun {
	return &ProbeRun{identity: d.Identity, epoch: d.Epoch, anchored: true}
}

// Anchor reports the epoch the run anchored at, ok false when no answer identified a
// server. Read it only after the run returned.
func (r *ProbeRun) Anchor() (epoch uint64, ok bool) { return r.epoch, r.anchored }

// State returns the current State.
func (c *Client) State() *State { return c.state.Load() }

// Current returns the installed detection while it is current, else nil.
func (c *Client) Current() *Detection { return c.state.Load().Det }

// Install stores d only into its own epoch's empty Det; it never changes Epoch, so the
// first of two detections drawn in one epoch stays.
func (c *Client) Install(d *Detection) {
	if d == nil {
		return
	}
	for {
		s := c.state.Load()
		if s.Epoch != d.Epoch || s.Det != nil || s.AppVersion != d.Identity.AppVersion {
			return
		}
		if c.state.CompareAndSwap(s, &State{Epoch: s.Epoch, AppVersion: s.AppVersion, Path: s.Path, Det: d}) {
			return
		}
	}
}

// MarkUnknown ends the detection of epoch at without naming another version: while the
// epoch is still at, it advances it. It returns the epoch it stored, ok false when the
// epoch had moved on, since whatever moved it is the newer evidence.
func (c *Client) MarkUnknown(path string, at uint64) (epoch uint64, ok bool) {
	for {
		s := c.state.Load()
		if s.Epoch != at {
			return 0, false
		}
		if c.afterCompare != nil {
			c.afterCompare()
		}
		if c.state.CompareAndSwap(s, &State{Epoch: s.Epoch + 1, AppVersion: s.AppVersion, Path: path}) {
			return s.Epoch + 1, true
		}
	}
}

// ChangedError builds the error of a refused send or a failed end check against the
// State s it compared. To is s.AppVersion only when that is a version other than from:
// a State naming from again shows no other version, only that from is unconfirmed.
func (c *Client) ChangedError(s *State, from string) *arrapi.ServerChangedError {
	e := &arrapi.ServerChangedError{Origin: c.origin, Path: s.Path, From: c.Present(from, ServerTextBytes)}
	if s.AppVersion != "" && s.AppVersion != from {
		e.To = c.Present(s.AppVersion, ServerTextBytes)
	}
	return e
}
