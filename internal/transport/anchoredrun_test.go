package transport

// AnchoredRun returns a run anchored at d's Identity and epoch, for reads judged as
// probes on a detection that already exists.
func AnchoredRun(d *Detection) *ProbeRun {
	return &ProbeRun{identity: d.Identity, epoch: d.Epoch, anchored: true}
}
