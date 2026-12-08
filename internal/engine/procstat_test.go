package engine

import "testing"

func TestProcCounters(t *testing.T) {
	busy, total := parseProcStat("cpu  10 1 5 100 4 0 2 1 7 0\ncpu0 1 1 1 1\n")
	if busy != 19 || total != 123 {
		t.Errorf("cpu: busy %d total %d", busy, total)
	}
	dev := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:  500 1 0 0 0 0 0 0  500 1 0 0 0 0 0 0
  eth0: 1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0
docker0:  70 1 0 0 0 0 0 0   80 1 0 0 0 0 0 0
vethab1:  70 1 0 0 0 0 0 0   80 1 0 0 0 0 0 0
 wlan0:   10 1 0 0 0 0 0 0   20 1 0 0 0 0 0 0
`
	if rx, tx := parseNetDev(dev); rx != 1010 || tx != 2020 {
		t.Errorf("net: %d %d", rx, tx)
	}
}
