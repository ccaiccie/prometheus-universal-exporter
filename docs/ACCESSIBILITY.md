# Accessibility and keyboard

This page tells how the web pages of the exporter and the target allocator
work with the keyboard, screen readers and both color themes. The pages are
the landing page (`/`), [`/collectors`](AUTHENTICATION.md#probing-from-the-browser),
the [status page](ENDPOINTS.md#status-page), the
[debug page](DEBUGGING.md#the-debug-page) (`/debug`) and the target
allocator's [status page](ALLOCATOR.md#status-page).

You can use all of the pages with the keyboard only. Prometheus, curl and the
other clients do not use the pages; nothing on this page changes a scrape.

## Keys

The modifier key is **⌘** on a Mac. On Linux and Windows, it is **Ctrl**.

| Key | Where | What it does |
| --- | --- | --- |
| Tab, Shift+Tab | all pages | Moves the focus to the next or the previous control. |
| Enter or Space | sortable table heading | Sorts the table by the column. A second press sorts it the other way. |
| ⌘+Enter or Ctrl+Enter | debug page, from anywhere on the page | Runs, as **Run** does. |
| Tab, Shift+Tab | debug page, collector editor | Indents or outdents the line or the selected lines by two spaces. |
| Esc, then Tab | debug page, collector editor | Leaves the editor. The keyboard is never caught in it. |
| ↑, ↓, Home, End | debug page, fold buttons beside the editor | Moves to the previous, the next, the first or the last fold button. |
| Enter | debug page, folded YAML | Opens the YAML for editing at the top line in view. |
| ⌘A or Ctrl+A | debug page, YAML in view | Selects the YAML, as in a text area. |
| Enter | debug page, value of the last request parameter | Adds a parameter row. |
| ⌘ or Ctrl and the mouse wheel, or a pinch | allocator status page, diagram | Zooms the diagram. The **−**, **+** and **Reset** buttons do the same. |

## Focus

- A 2 px ring in the accent color shows the control that has the focus
  (`:focus-visible`), in both themes.
- When a request parameter row is removed on the debug page, the focus goes
  to the row that took its place, the row before it, or the button that adds
  a row. It is not lost to the top of the page.
- Typing in a table's filter box does not lose the focus or the caret when
  the page refreshes its content.
- Nothing on the debug page runs before **Run** is pressed, also when the
  page opens from a link with a collector and a target in its address.

## Names and structure

- Each page has `lang="en"`, one `h1` heading, and a browser tab title such
  as "Collectors · Prometheus Universal Exporter".
- Each input, select and text area has a label or an `aria-label`. A request
  parameter with a bad name is marked `aria-invalid`.
- A sortable table's headings are buttons with `aria-sort`. Without
  JavaScript they stay plain headings, and the filter box is hidden.
- The count of the rows that match a filter, the refresh state of the status
  pages, the zoom level of the allocator's diagram and the debug page's
  result are live regions (`aria-live="polite"`). A screen reader reads them
  when they change.
- The debug page's result views (**Table**, **Text**, **OTLP**) are tabs
  (`role="tab"`, `aria-selected`). The copy buttons are toggle buttons
  (`aria-pressed`), and the response modes are a radio group.
- The status page's strip of recent results is hidden from screen readers
  (`aria-hidden`), and a text for screen readers (`sr-only`) tells the same.
- The dangerous debug mode warning is an alert (`role="alert"`).
- The `/collectors` form also probes with JavaScript off, without a target
  credential.

## Color and contrast

The theme picker in each page's bar has **Auto** (the default, which
follows the browser's light or dark preference), **Light** and **Dark**. The
choice is kept in the browser. `color-scheme` follows the theme, so the
browser's own scrollbars and form controls match it. The layout works at
phone width.

Tests read the pages' colors and check them in both themes:

- `internal/pagekit/contrast_test.go`: all text colors, muted text and links
  on every background at 4.5:1 or more; the border of a field at 3:1 or more
  (WCAG 1.4.11); the focus ring on every element that the keyboard focuses.
- `internal/exporter/chaindiagramcolours_http_test.go`,
  `internal/allocator/barcolours_test.go` and
  `internal/allocator/topology_test.go`: the workflow diagram, the bars and
  the topology diagram in both themes.

The debug page's JSON viewer colors are 5.5:1 or more, and its YAML editor
colors 4.5:1 or more, on their backgrounds.

## Known gaps

- The pages have no **Skip to the content** link.
- The result tabs of the debug page are reached with Tab, not with the arrow
  keys of the WAI-ARIA tabs pattern.
- No full check with a tool such as [axe-core](https://github.com/dequelabs/axe-core)
  is recorded yet.

## Check the pages

1. Run an example with the debug page on:
   `make run EXAMPLE=open-meteo PORT=9115 ARGS=--web.debug=edit`.
2. Run axe-core on each page, in the light and the dark theme, at a desktop
   width (1440 px) and a phone width (390 px).
3. Push Tab on each page. Make sure that each stop shows the focus ring.
