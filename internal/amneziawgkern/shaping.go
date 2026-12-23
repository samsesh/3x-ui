package amneziawgkern

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/amneziawg"
)

// shapingCommands returns the tc commands that replace iface's traffic
// shaping with one HTB class per limited peer on egress (download) and one
// ingress police filter per limited peer (upload). The first two commands
// always delete the old qdiscs, so an empty plan stops shaping instead of
// leaving stale limits behind.
//
// shortcut: only IPv4 peer addresses are shaped; add ip6 u32 matches when
// IPv6 speed limits matter.
func shapingCommands(iface string, peers []amneziawg.Peer) [][]string {
	cmds := [][]string{
		{"tc", "qdisc", "del", "dev", iface, "root"},
		{"tc", "qdisc", "del", "dev", iface, "ingress"},
	}

	type planned struct {
		ips      []string
		up, down int
	}
	var limited []planned
	for _, p := range peers {
		ips := ipv4Hosts(p.AllowedIPs)
		if len(ips) == 0 || (p.SpeedLimitUp <= 0 && p.SpeedLimitDown <= 0) {
			continue
		}
		limited = append(limited, planned{ips: ips, up: p.SpeedLimitUp, down: p.SpeedLimitDown})
	}
	if len(limited) == 0 {
		return cmds
	}

	needDown, needUp := false, false
	for _, p := range limited {
		needDown = needDown || p.down > 0
		needUp = needUp || p.up > 0
	}
	if needDown {
		cmds = append(cmds,
			[]string{"tc", "qdisc", "add", "dev", iface, "root", "handle", "1:", "htb", "default", "1"},
			[]string{"tc", "class", "add", "dev", iface, "parent", "1:", "classid", "1:1", "htb", "rate", "100gbit"},
		)
	}
	if needUp {
		cmds = append(cmds, []string{"tc", "qdisc", "add", "dev", iface, "handle", "ffff:", "ingress"})
	}
	for i, p := range limited {
		classid := fmt.Sprintf("1:%d", 10+i)
		if p.down > 0 {
			rate := fmt.Sprintf("%dkbit", p.down)
			cmds = append(cmds, []string{
				"tc", "class", "add", "dev", iface, "parent", "1:", "classid", classid,
				"htb", "rate", rate, "ceil", rate,
			})
			for _, ip := range p.ips {
				cmds = append(cmds, []string{
					"tc", "filter", "add", "dev", iface, "protocol", "ip", "parent", "1:0",
					"prio", "1", "u32", "match", "ip", "dst", ip + "/32", "flowid", classid,
				})
			}
		}
		if p.up > 0 {
			rate := fmt.Sprintf("%dkbit", p.up)
			for _, ip := range p.ips {
				cmds = append(cmds, []string{
					"tc", "filter", "add", "dev", iface, "parent", "ffff:", "protocol", "ip",
					"u32", "match", "ip", "src", ip + "/32", "police", "rate", rate, "burst", "32k", "drop",
				})
			}
		}
	}
	return cmds
}

// ipv4Hosts extracts the sorted, de-duplicated IPv4 addresses from a peer's
// allowed IPs, dropping prefixes and anything unparseable.
func ipv4Hosts(allowed []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range allowed {
		var addr netip.Addr
		if prefix, err := netip.ParsePrefix(raw); err == nil {
			addr = prefix.Addr()
		} else if parsed, err := netip.ParseAddr(raw); err == nil {
			addr = parsed
		} else {
			continue
		}
		addr = addr.Unmap()
		if !addr.Is4() || seen[addr.String()] {
			continue
		}
		seen[addr.String()] = true
		out = append(out, addr.String())
	}
	sort.Strings(out)
	return out
}

// shapingFP fingerprints what shaping depends on, so a reconcile only reruns
// tc when a peer's addresses or limits actually changed.
func shapingFP(peers []amneziawg.Peer) string {
	var lines []string
	for _, p := range peers {
		ips := ipv4Hosts(p.AllowedIPs)
		if len(ips) == 0 || (p.SpeedLimitUp <= 0 && p.SpeedLimitDown <= 0) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s|%d|%d|%s", p.Email, p.SpeedLimitUp, p.SpeedLimitDown, strings.Join(ips, ",")))
	}
	sort.Strings(lines)
	return strings.Join(lines, ";")
}
