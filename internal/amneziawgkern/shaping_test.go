package amneziawgkern

import (
	"slices"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/amneziawg"
)

func commandStrings(cmds [][]string) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = strings.Join(c, " ")
	}
	return out
}

func TestShapingCommandsNothingToShape(t *testing.T) {
	cmds := commandStrings(shapingCommands("awg1", []amneziawg.Peer{
		{Email: "a", AllowedIPs: []string{"10.8.0.2/32"}},
		{Email: "b", AllowedIPs: []string{"10.8.0.3/32"}, SpeedLimitUp: 0, SpeedLimitDown: 0},
	}))
	want := []string{
		"tc qdisc del dev awg1 root",
		"tc qdisc del dev awg1 ingress",
	}
	if !slices.Equal(cmds, want) {
		t.Fatalf("commands = %q, want %q", cmds, want)
	}
}

func TestShapingCommandsBothDirections(t *testing.T) {
	cmds := commandStrings(shapingCommands("awg7", []amneziawg.Peer{
		{
			Email:          "alice",
			AllowedIPs:     []string{"10.8.0.2/32", "10.8.0.2", "fd00::2/128"},
			SpeedLimitUp:   512,
			SpeedLimitDown: 1024,
		},
	}))
	for _, want := range []string{
		"tc qdisc del dev awg7 root",
		"tc qdisc del dev awg7 ingress",
		"tc qdisc add dev awg7 root handle 1: htb default 1",
		"tc class add dev awg7 parent 1: classid 1:1 htb rate 100gbit",
		"tc qdisc add dev awg7 handle ffff: ingress",
		"tc class add dev awg7 parent 1: classid 1:10 htb rate 1024kbit ceil 1024kbit",
		"tc filter add dev awg7 protocol ip parent 1:0 prio 1 u32 match ip dst 10.8.0.2/32 flowid 1:10",
		"tc filter add dev awg7 parent ffff: protocol ip u32 match ip src 10.8.0.2/32 police rate 512kbit burst 32k drop",
	} {
		if !slices.Contains(cmds, want) {
			t.Fatalf("missing %q in %q", want, cmds)
		}
	}
	// The IPv6 address and the duplicate IPv4 address shape nothing extra.
	if got := strings.Count(strings.Join(cmds, "\n"), "fd00::2"); got != 0 {
		t.Fatalf("IPv6 address shaped %d times, want 0", got)
	}
	if got := strings.Count(strings.Join(cmds, "\n"), "match ip dst 10.8.0.2/32"); got != 1 {
		t.Fatalf("duplicate IPv4 matched %d times, want 1", got)
	}
}

func TestShapingCommandsOnlyOneDirection(t *testing.T) {
	upOnly := commandStrings(shapingCommands("awg2", []amneziawg.Peer{
		{Email: "a", AllowedIPs: []string{"10.8.0.2"}, SpeedLimitUp: 256},
	}))
	if slices.ContainsFunc(upOnly, func(c string) bool { return strings.Contains(c, "htb") }) {
		t.Fatalf("upload-only plan adds an egress qdisc: %q", upOnly)
	}
	downOnly := commandStrings(shapingCommands("awg2", []amneziawg.Peer{
		{Email: "a", AllowedIPs: []string{"10.8.0.2"}, SpeedLimitDown: 256},
	}))
	if slices.ContainsFunc(downOnly, func(c string) bool { return strings.Contains(c, "handle ffff: ingress") }) {
		t.Fatalf("download-only plan adds an ingress qdisc: %q", downOnly)
	}
}

func TestShapingCommandsSecondPeerGetsItsOwnClass(t *testing.T) {
	cmds := commandStrings(shapingCommands("awg3", []amneziawg.Peer{
		{Email: "a", AllowedIPs: []string{"10.8.0.2"}, SpeedLimitDown: 100},
		{Email: "b", AllowedIPs: []string{"10.8.0.3"}, SpeedLimitDown: 200},
	}))
	for _, want := range []string{
		"tc class add dev awg3 parent 1: classid 1:10 htb rate 100kbit ceil 100kbit",
		"tc class add dev awg3 parent 1: classid 1:11 htb rate 200kbit ceil 200kbit",
		"tc filter add dev awg3 protocol ip parent 1:0 prio 1 u32 match ip dst 10.8.0.2/32 flowid 1:10",
		"tc filter add dev awg3 protocol ip parent 1:0 prio 1 u32 match ip dst 10.8.0.3/32 flowid 1:11",
	} {
		if !slices.Contains(cmds, want) {
			t.Fatalf("missing %q in %q", want, cmds)
		}
	}
}

func TestShapingFingerprintIgnoresOrderAndUnlimitedPeers(t *testing.T) {
	a := amneziawg.Peer{Email: "a", AllowedIPs: []string{"10.8.0.2"}, SpeedLimitUp: 100}
	b := amneziawg.Peer{Email: "b", AllowedIPs: []string{"10.8.0.3"}, SpeedLimitDown: 200}
	plain := amneziawg.Peer{Email: "c", AllowedIPs: []string{"10.8.0.4"}}

	if shapingFP([]amneziawg.Peer{a, b, plain}) != shapingFP([]amneziawg.Peer{b, a}) {
		t.Fatal("fingerprint depends on peer order or counts unlimited peers")
	}
	if shapingFP([]amneziawg.Peer{a}) == shapingFP([]amneziawg.Peer{{Email: "a", AllowedIPs: []string{"10.8.0.2"}, SpeedLimitUp: 200}}) {
		t.Fatal("fingerprint ignores a limit change")
	}
}
