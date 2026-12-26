package mutegesture

import (
	"testing"
	"time"
)

func TestPress(t *testing.T) {
	var press Press
	start := time.Now()
	if press.Up(start) || !press.Down(start) || press.Down(start.Add(time.Second)) {
		t.Fatal("orphan or duplicate event altered press")
	}
	if !press.Up(start.Add(Hold - time.Millisecond)) {
		t.Fatal("short press did not toggle mute")
	}
	press.Down(start)
	if press.Up(start.Add(Hold)) {
		t.Fatal("five-second hold toggled mute")
	}
	press.Down(start)
	press.Reset()
	if press.Up(start.Add(time.Second)) {
		t.Fatal("resync event toggled mute")
	}
}
