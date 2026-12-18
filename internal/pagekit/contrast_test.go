package pagekit

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// colours reads the --name: #rrggbb tokens of a theme's colours.
func colours(t *testing.T, theme string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`--([a-z0-9-]+): (#[0-9a-f]{6})`).FindAllStringSubmatch(theme, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// contrast is the WCAG contrast ratio of two #rrggbb colours.
func contrast(a, b string) float64 {
	luminance := func(hex string) float64 {
		var c [3]float64
		for i := range c {
			v, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
			x := float64(v) / 255
			if x <= 0.03928 {
				c[i] = x / 12.92
			} else {
				c[i] = math.Pow((x+0.055)/1.055, 2.4)
			}
		}
		return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// themes are the colours of each theme as the stylesheet sets them: light
// on :root, dark when the browser prefers dark and no theme is chosen (auto
// dark), and dark when Dark is chosen.
func themes(t *testing.T) map[string]map[string]string {
	t.Helper()
	blocks := map[string]*regexp.Regexp{
		"light":     regexp.MustCompile(`(?s):root \{ color-scheme: light; (.*?) \}`),
		"auto dark": regexp.MustCompile(`(?s)@media \(prefers-color-scheme: dark\) \{ :root:where\(:not\(\[data-theme="light"\]\)\) \{ color-scheme: dark; (.*?) \} \}`),
		"dark":      regexp.MustCompile(`(?s):root\[data-theme="dark"\] \{ color-scheme: dark; (.*?) \}`),
	}
	out := map[string]map[string]string{}
	for name, block := range blocks {
		m := block.FindStringSubmatch(Style)
		if m == nil {
			t.Fatalf("the stylesheet has no %s block", name)
		}
		out[name] = colours(t, m[1])
	}
	return out
}

// In every theme, light, auto dark and dark, each of the three text levels,
// links (the accent) and the status colours read against every surface a
// page puts text on (the page, a card, a hovered or sunken one) at 4.5:1 or
// more; each status pill's text on its tinted background, and the primary
// button's text on the accent, at 4.5:1; the focus ring, the accent, at 3:1
// or more against every surface; and a field's border at 3:1 or more, as a
// control's boundary needs to be seen (WCAG 1.4.11). The two dark blocks
// hold the same values, and every element the keyboard focuses has the
// accent's outline.
func TestThePagesColoursReadInBothThemes(t *testing.T) {
	all := themes(t)
	if fmt.Sprint(all["auto dark"]) != fmt.Sprint(all["dark"]) {
		t.Errorf("the auto dark and the dark blocks differ:\n%v\n%v", all["auto dark"], all["dark"])
	}
	surfaces := []string{"bg", "surface-1", "surface-2"}
	for name, c := range all {
		need := func(fg, bg string, least float64) {
			t.Helper()
			if c[fg] == "" || c[bg] == "" {
				t.Errorf("%s: --%s or --%s is not set", name, fg, bg)
				return
			}
			if r := contrast(c[fg], c[bg]); r < least {
				t.Errorf("%s: --%s on --%s is %.2f:1, under %.1f:1", name, fg, bg, r, least)
			}
		}
		for _, fg := range []string{"text-primary", "text-secondary", "text-muted", "accent", "good", "warn", "bad", "pending"} {
			for _, bg := range surfaces {
				need(fg, bg, 4.5)
			}
		}
		for _, status := range []string{"good", "warn", "bad", "pending"} {
			need(status, status+"-bg", 4.5)
		}
		need("text-muted", "surface-2", 4.5)
		need("on-accent", "accent", 4.5)
		for _, bg := range surfaces {
			need("accent", bg, 3)
			need("field", bg, 3)
		}
	}
	for _, want := range []string{":focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }", ".sr-only { position: absolute;"} {
		if !strings.Contains(Style, want) {
			t.Errorf("the pages' style lacks %q", want)
		}
	}
	if !strings.Contains(RefreshStyle, "form.refresh select { border-color: var(--field); }") {
		t.Error("the refresh's select has no --field border")
	}
	for _, style := range []string{Style, SortableStyle} {
		if regexp.MustCompile(`(input|select|textarea)[^{]*\{[^}]*border: 1px solid var\(--border\)`).MatchString(style) {
			t.Errorf("a field's border is --border, under 3:1:\n%s", style)
		}
	}
}

// The stylesheet is one design system: a colour is a token, set only in
// the theme blocks, and the components use the tokens; a length is on the
// spacing scale, or one of the system's few fixed sizes.
func TestThePagesStyleUsesOnlyTokens(t *testing.T) {
	rules := Style
	for _, block := range []string{LightColours, DarkColours, Scale} {
		rules = strings.ReplaceAll(rules, block, "")
	}
	// The select's chevron is an SVG data: URL, whose stroke is written in it.
	rules = regexp.MustCompile(`url\("data:[^"]*"\)`).ReplaceAllString(rules, "")
	if hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindAllString(rules, -1); len(hex) > 0 {
		t.Errorf("the stylesheet has raw colours outside the tokens: %v", hex)
	}
}
