package ytmusic

import (
	"os"
	"testing"
)

func TestLiveGated(t *testing.T) {
	if os.Getenv("YTM_LIVE") != "1" {
		t.Skip("set YTM_LIVE=1")
	}
}

func TestLiveSearch(t *testing.T) { // want live-test-gate
	t.Log("talks to the network")
}
