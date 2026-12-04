// Package portlist parses and formats lists of ports such as "30000-30019,30100",
// the form in which a relay's compose file names its published UDP ports.
package portlist

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Range is an inclusive range of ports.
type Range struct {
	Start, End int
}

func (r Range) String() string {
	if r.Start == r.End {
		return strconv.Itoa(r.Start)
	}
	return strconv.Itoa(r.Start) + "-" + strconv.Itoa(r.End)
}

// Parse reads comma separated ports and ranges ("a-b"), each within 1-65535.
// Whitespace around the items is ignored. It returns the ports sorted and
// without duplicates; an empty string gives none. maxPorts > 0 rejects a list
// of more ports, before any range is expanded.
func Parse(s string, maxPorts int) ([]int, error) {
	var ports []int
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		lo, hi, isRange := strings.Cut(item, "-")
		start, err := parsePort(strings.TrimSpace(lo))
		if err != nil {
			return nil, err
		}
		end := start
		if isRange {
			if end, err = parsePort(strings.TrimSpace(hi)); err != nil {
				return nil, err
			}
			if end < start {
				return nil, fmt.Errorf("port range %q runs backwards", item)
			}
		}
		if maxPorts > 0 && len(ports)+end-start+1 > maxPorts {
			return nil, fmt.Errorf("more than %d ports", maxPorts)
		}
		for p := start; p <= end; p++ {
			ports = append(ports, p)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports), nil
}

func parsePort(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("%q is not a port number", s)
	}
	return p, nil
}

// Ranges merges sorted ports without duplicates, as Parse returns them, into
// ranges of consecutive ports.
func Ranges(ports []int) []Range {
	var out []Range
	for _, p := range ports {
		if n := len(out); n > 0 && out[n-1].End+1 == p {
			out[n-1].End = p
			continue
		}
		out = append(out, Range{p, p})
	}
	return out
}

// Format writes sorted ports without duplicates in the compact form Parse reads.
func Format(ports []int) string {
	parts := make([]string, 0, len(ports))
	for _, r := range Ranges(ports) {
		parts = append(parts, r.String())
	}
	return strings.Join(parts, ",")
}
