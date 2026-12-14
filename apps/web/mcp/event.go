package mcp

import (
	"fmt"
	"strings"

	"app/models"
	"app/telemetry"
)

// Limits of an event in a tool's answer, on top of EventView's.
const (
	maxFramesShown  = 30  // per exception: in-app frames first
	maxBreadcrumbs  = 20  // the most recent
	maxTags         = 50  // tags shown
	maxHeaders      = 30  // request headers shown
	maxValue        = 300 // a tag, a header, a breadcrumb's data
	maxRequestBody  = 2 << 10
	maxExceptionMsg = 4 << 10
)

// writeEvent writes an event of an issue: the exception chain with its
// frames, the message, the request, the tags and the last breadcrumbs, all
// of it from the SDK and delimited.
func writeEvent(b *strings.Builder, c *call, s scope, issue *models.Issue, v telemetry.EventView) {
	id := strings.ReplaceAll(v.EventID, "-", "")
	fmt.Fprintf(b, "Event `%s` at %s · level %s · platform %s", id, when(v.OccurredAt), sdkText(v.Level), sdkText(v.Platform))
	if v.Environment != "" {
		fmt.Fprintf(b, " · environment %s", sdkText(v.Environment))
	}
	if v.Release != "" {
		fmt.Fprintf(b, " · release %s", sdkText(v.Release))
	}
	if v.SDK != "" {
		fmt.Fprintf(b, " · SDK %s", sdkText(v.SDK))
	}
	fmt.Fprintf(b, "\nDashboard: %s\n", c.link("%s/issues/%d/events/%s", s.path(), issue.ID, id))
	// The payload's trace id, as the SDK sent it: shown only when it is one.
	if id := eventID(v.TraceID); id != "" {
		fmt.Fprintf(b, "Trace: `%s` (get_trace with project %q)\n", id, s.name())
	}

	if len(v.Exceptions) > 0 {
		b.WriteString("\n### Exceptions, most recent first; frames innermost first\n")
		if v.Minified {
			b.WriteString("\nThe stack trace is minified: no source maps.\n")
		}
	}
	for i, e := range v.Exceptions {
		fmt.Fprintf(b, "\n#### %d. %s", i+1, sdkText(e.Type))
		if e.Handled != nil {
			fmt.Fprintf(b, " (handled: %t", *e.Handled)
			if e.Mechanism != "" {
				fmt.Fprintf(b, ", mechanism %s", sdkText(e.Mechanism))
			}
			b.WriteString(")")
		}
		b.WriteString("\n\n")
		if e.Value != "" {
			b.WriteString(sdkBlock(clip(e.Value, maxExceptionMsg)) + "\n\n")
		}
		writeFrames(b, e)
	}

	if v.Message != nil && v.Message.Formatted != "" {
		b.WriteString("\n### Message\n\n" + sdkBlock(clip(v.Message.Formatted, maxExceptionMsg)) + "\n")
	}
	if r := v.Request; r != nil {
		var lines []string
		lines = append(lines, strings.TrimSpace(r.Method+" "+r.URL))
		for i, h := range r.Headers {
			if i == maxHeaders {
				lines = append(lines, fmt.Sprintf("(%d more headers)", len(r.Headers)-maxHeaders))
				break
			}
			lines = append(lines, h.Key+": "+clip(h.Value, maxValue))
		}
		for _, q := range r.Query {
			lines = append(lines, "query "+q.Key+"="+clip(q.Value, maxValue))
		}
		if r.Data != "" {
			lines = append(lines, "body "+clip(r.Data, maxRequestBody))
		}
		b.WriteString("\n### Request (sensitive headers and fields are scrubbed by Ronda)\n\n" + sdkBlock(strings.Join(lines, "\n")) + "\n")
	}
	if len(v.Tags) > 0 {
		var lines []string
		for i, t := range v.Tags {
			if i == maxTags {
				lines = append(lines, fmt.Sprintf("(%d more tags)", len(v.Tags)-maxTags))
				break
			}
			lines = append(lines, t.Key+"="+clip(t.Value, maxValue))
		}
		b.WriteString("\n### Tags\n\n" + sdkBlock(strings.Join(lines, "\n")) + "\n")
	}
	if n := len(v.Breadcrumbs); n > 0 {
		crumbs := v.Breadcrumbs[max(0, n-maxBreadcrumbs):]
		var lines []string
		for _, crumb := range crumbs {
			line := ""
			if crumb.Timestamp != nil {
				line = crumb.Timestamp.UTC().Format("15:04:05.000") + " "
			}
			line += strings.TrimSpace(strings.Join([]string{crumb.Level, crumb.Category, crumb.Type}, " ")) + " " + clip(crumb.Message, maxValue)
			if crumb.Data != "" {
				line += " " + clip(crumb.Data, maxValue)
			}
			lines = append(lines, line)
		}
		fmt.Fprintf(b, "\n### Breadcrumbs, the last %d of %d, oldest first\n\n%s\n", len(crumbs), n, sdkBlock(strings.Join(lines, "\n")))
	}
}

// writeFrames writes up to maxFramesShown frames of an exception, in-app
// ones first and with their source context, in the order of the trace.
func writeFrames(b *strings.Builder, e telemetry.Exception) {
	if len(e.Frames) == 0 {
		b.WriteString("No stack trace.\n")
		return
	}
	shown := make([]bool, len(e.Frames))
	n := 0
	for _, inApp := range []bool{true, false} {
		for i, f := range e.Frames {
			if n < maxFramesShown && f.InApp == inApp {
				shown[i] = true
				n++
			}
		}
	}
	var lines []string
	for i, f := range e.Frames {
		if !shown[i] {
			continue
		}
		at := f.File
		if f.Line > 0 {
			at += fmt.Sprintf(":%d", f.Line)
			if f.Column > 0 {
				at += fmt.Sprintf(":%d", f.Column)
			}
		}
		line := "at " + f.Function + " (" + at + ")"
		if f.InApp {
			line += " [in app]"
		}
		lines = append(lines, line)
		if !f.InApp {
			continue
		}
		first := f.Line - len(f.PreContext)
		for j, code := range f.PreContext {
			lines = append(lines, fmt.Sprintf("    %5d | %s", first+j, code))
		}
		if f.ContextLine != nil {
			lines = append(lines, fmt.Sprintf("  > %5d | %s", f.Line, *f.ContextLine))
		}
		for j, code := range f.PostContext {
			lines = append(lines, fmt.Sprintf("    %5d | %s", f.Line+1+j, code))
		}
	}
	b.WriteString(sdkBlock(strings.Join(lines, "\n")) + "\n")
	if hidden := len(e.Frames) - n + e.FramesOmitted; hidden > 0 {
		fmt.Fprintf(b, "(%d frames not shown: outside the app, past %d.)\n", hidden, maxFramesShown)
	}
}
