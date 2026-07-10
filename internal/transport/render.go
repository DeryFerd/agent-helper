package transport

import (
	"fmt"
	"io"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// RenderRoutePlan writes an A→B journey as text or JSON.
func RenderRoutePlan(w io.Writer, plan *RoutePlan, asJSON bool) error {
	if asJSON {
		return output.JSON(w, plan)
	}

	var b strings.Builder
	if len(plan.FromStops) == 0 {
		fmt.Fprintf(&b, "No stops match --from %q.\n", plan.FromQuery)
	}
	if len(plan.ToStops) == 0 {
		fmt.Fprintf(&b, "No stops match --to %q.\n", plan.ToQuery)
	}
	if len(plan.FromStops) == 0 || len(plan.ToStops) == 0 {
		return writeString(w, b.String())
	}

	if len(plan.Legs) == 0 {
		fmt.Fprintf(&b, "No route found from %q to %q", plan.FromQuery, plan.ToQuery)
		if plan.Source == "legacy" {
			b.WriteString(" (no direct route; transfer planning unavailable)")
		}
		b.WriteString(".\n")
		return writeString(w, b.String())
	}

	fmt.Fprintf(&b, "Route from %q to %q (%s):\n", plan.FromQuery, plan.ToQuery, transfersLabel(plan.Transfers))
	for i, leg := range plan.Legs {
		if i > 0 {
			fmt.Fprintf(&b, "  → transfer at %s\n", refLabel(leg.Board))
		}
		fmt.Fprintf(&b, "  Leg %d: %s %s → %s\n", i+1, transportLabel(leg.Transport),
			output.Line(leg.RouteNum), output.Line(leg.Direction))
		fmt.Fprintf(&b, "    board:  %s\n", refLabel(leg.Board))
		fmt.Fprintf(&b, "    alight: %s (%d stops)\n", refLabel(leg.Alight), leg.Hops)
	}
	return writeString(w, b.String())
}

// transfersLabel describes a journey's transfer count for the text header.
func transfersLabel(transfers int) string {
	switch {
	case transfers <= 0:
		return "direct"
	case transfers == 1:
		return "1 transfer"
	default:
		return fmt.Sprintf("%d transfers", transfers)
	}
}

// RenderDepartures writes upcoming departures as text or JSON.
func RenderDepartures(w io.Writer, view *DepartureView, asJSON bool) error {
	if asJSON {
		return output.JSON(w, view)
	}

	var b strings.Builder
	if view.Stop.ID == "" {
		fmt.Fprintf(&b, "No stops match --stop %q.\n", view.Query)
		return writeString(w, b.String())
	}
	fmt.Fprintf(&b, "Departures from %s (as of %s)\n", output.Line(view.Stop.Name), view.ReferenceTime)
	if len(view.Departures) == 0 {
		b.WriteString("  (no upcoming departures)\n")
		return writeString(w, b.String())
	}
	for _, d := range view.Departures {
		lf := ""
		if d.LowFloor {
			lf = "  ♿"
		}
		fmt.Fprintf(&b, "  %-6s %-4s %-8s %-6s → %s%s\n",
			d.Expected, d.In, transportLabel(d.Transport),
			output.Line(d.RouteNum), output.Line(d.Destination), lf)
	}
	return writeString(w, b.String())
}

// RenderLineInfo writes a line's directions as text or JSON.
func RenderLineInfo(w io.Writer, info *LineInfo, asJSON bool) error {
	if asJSON {
		return output.JSON(w, info)
	}

	var b strings.Builder
	if len(info.Directions) == 0 {
		fmt.Fprintf(&b, "No line matches --line %q", info.Line)
		if info.Transport != "" {
			fmt.Fprintf(&b, " --transport %q", info.Transport)
		}
		b.WriteString(".\n")
		return writeString(w, b.String())
	}
	for i, d := range info.Directions {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s %s → %s\n", transportLabel(d.Transport), info.Line, output.Line(d.Direction))
		if d.WeekdayNames != "" {
			fmt.Fprintf(&b, "  runs: %s\n", d.WeekdayNames)
		}
		fmt.Fprintf(&b, "  stops (%d):\n", len(d.Stops))
		for j, s := range d.Stops {
			fmt.Fprintf(&b, "    %2d. %s\n", j+1, refLabel(s))
		}
	}
	return writeString(w, b.String())
}

// transportLabel humanizes a transport code for text output.
func transportLabel(t string) string {
	switch t {
	case "bus":
		return "bus"
	case "trol":
		return "trolley"
	case "tram":
		return "tram"
	case "regionalbus":
		return "regional bus"
	case "commercialbus":
		return "commercial bus"
	case "nightbus":
		return "night bus"
	default:
		return t
	}
}

// refLabel renders a stop reference, preferring its name and falling back to
// ID. Both come from the remote feed, so they are sanitized for text output.
func refLabel(r StopRef) string {
	if name := output.Line(r.Name); name != "" {
		return name
	}
	return "#" + output.Line(r.ID)
}

func writeString(w io.Writer, s string) error {
	_, err := io.WriteString(w, s)
	return err
}
