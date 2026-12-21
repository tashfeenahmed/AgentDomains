package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// cmdVisits prints visitor stats for one name. Only traffic that reaches our
// edge is counted (a forward or a proxy); a plain DNS record is never seen. A
// free account gets the period total and the upgrade line; Pro also gets the
// daily series and top countries.
func cmdVisits(args []string) {
	fs, g := newFlagSet("visits")
	days := fs.Int("days", 0, "how many days back to count, 1 to 90 (default 30)")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains visits <label> [--days 30] [--domain makes.fyi]")
	}
	if *days < 0 {
		fail("--days must be a positive number of days")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	checkName(c.Do("GET", visitsPath(pos[0], g, *days), nil, &resp), g)
	out(g, resp, func(m map[string]any) { printVisits(os.Stdout, m) })
}

// visitsPath is the visits endpoint for label, with the domain and the day
// count as query parameters when set.
func visitsPath(label string, g *globals, days int) string {
	p := resourcePath(label, g, "/visits")
	if days > 0 {
		sep := "?"
		if strings.Contains(p, "?") {
			sep = "&"
		}
		p += sep + "days=" + strconv.Itoa(days)
	}
	return p
}

// printVisits renders the visits response. Keep this pure: visits_test.go
// pins it.
func printVisits(w io.Writer, m map[string]any) {
	fmt.Fprintf(w, "%v, last %v days\n", m["fqdn"], num(m["days"]))
	if t, ok := m["total"].(map[string]any); ok {
		fmt.Fprintf(w, "  total: %v requests, %v page views\n", num(t["requests"]), num(t["page_views"]))
	}
	if daily, ok := m["daily"].([]any); ok && len(daily) > 0 {
		fmt.Fprintln(w, "  daily:")
		for _, d := range daily {
			if row, ok := d.(map[string]any); ok {
				fmt.Fprintf(w, "    %v  %v requests, %v page views\n", row["day"], num(row["requests"]), num(row["page_views"]))
			}
		}
	}
	if cs, ok := m["top_countries"].([]any); ok && len(cs) > 0 {
		fmt.Fprintln(w, "  top countries:")
		for _, c := range cs {
			if row, ok := c.(map[string]any); ok {
				fmt.Fprintf(w, "    %v  %v requests\n", row["country"], num(row["requests"]))
			}
		}
	}
	if n, ok := m["note"].(string); ok && n != "" {
		fmt.Fprintf(w, "\n  Note: %s\n", n)
	}
	if more, ok := m["more"].(string); ok && more != "" {
		fmt.Fprintf(w, "\n  %s\n", more)
	}
}

// num prints a JSON number without a trailing ".0" or exponent.
func num(v any) any {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return v
}
