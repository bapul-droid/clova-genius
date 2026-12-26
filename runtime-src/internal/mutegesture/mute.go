package mutegesture

import "time"

const (
	Key       = 112
	Hold      = 5 * time.Second
	MutedFile = "/tmp/clova-wifi/mic-muted"
)

// Press tracks one physical press. Repeat events are ignored by the caller.
type Press struct {
	start time.Time
}

func (p *Press) Down(now time.Time) bool {
	if !p.start.IsZero() {
		return false
	}
	p.start = now
	return true
}

func (p *Press) Up(now time.Time) bool {
	short := !p.start.IsZero() && now.Sub(p.start) < Hold
	p.Reset()
	return short
}

func (p *Press) Reset() {
	p.start = time.Time{}
}
