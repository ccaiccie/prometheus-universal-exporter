#!/usr/bin/env python3
"""Writes a chart release's changes into Chart.yaml for Artifact Hub.

Artifact Hub shows a chart version's changelog from the version's
artifacthub.io/changes annotation, not from CHANGELOG.md. release-chart.yml
runs this before it packages the chart, so the annotation is the release's
section of CHANGELOG.md, `## chart X.Y.Z`, and the section stays the one
place the changes are written:

    python3 tools/chart-changes.py 1.8.0 charts/prometheus-universal-exporter/Chart.yaml

Each line of the section is a change: one of `### What changed for you` is
of the kind changed, of `### New` added and of `### Fixed` fixed. Its
Markdown links become the change's links, by their text, a link into the
repository made a URL on its main branch, and are written as their text in
the description. A third argument names another changelog, for the tests.

It fails, before anything is packaged, when the section is missing or holds
no change, or when Chart.yaml has the annotation already. It uses the
standard library alone and writes each value as a JSON string, which YAML
reads as it is.
"""

import json
import re
import sys

KINDS = {"What changed for you": "changed", "New": "added", "Fixed": "fixed"}
LINK = re.compile(r"\[([^\]]+)\]\(([^)\s]+)\)")
ANNOTATION = "artifacthub.io/changes"


def section(changelog, version):
    """The lines of the chart release's section of changelog."""
    heading = "## chart " + version
    lines, inside, found = [], False, False
    with open(changelog, encoding="utf-8") as handle:
        for line in handle.read().splitlines():
            if line == heading:
                inside = found = True
                continue
            if inside and line.startswith("## "):
                break
            if inside:
                lines.append(line)
    if not found:
        sys.exit("chart-changes: %s has no %r section" % (changelog, heading))
    return lines


def changes(lines, repository):
    """The changes of a section's lines: their kind, description and links."""
    out, kind, item = [], None, None
    for line in lines:
        if line.startswith("### "):
            title = line[4:].strip()
            if title not in KINDS:
                sys.exit("chart-changes: the section has a subsection %r, not one of %s" % (title, ", ".join(KINDS)))
            kind, item = KINDS[title], None
            continue
        if line.startswith("- "):
            if kind is None:
                sys.exit("chart-changes: a change comes before the first subsection")
            item = {"kind": kind, "text": line[2:].strip()}
            out.append(item)
        elif line.strip() and item is not None:
            item["text"] += " " + line.strip()
        elif line.strip():
            sys.exit("chart-changes: %r is no change of a list" % line)
    if not out:
        sys.exit("chart-changes: the section holds no change")
    for item in out:
        links = []
        for name, url in LINK.findall(item["text"]):
            if not re.match(r"https?://", url):
                url = repository + "/blob/main/" + url.lstrip("./")
            links.append({"name": name, "url": url})
        item["description"] = LINK.sub(r"\1", item.pop("text"))
        item["links"] = links
    return out


def annotation(items):
    """The annotation's lines, indented under annotations:."""
    lines = ["  %s: |" % ANNOTATION]
    for item in items:
        lines.append("    - kind: " + item["kind"])
        lines.append("      description: " + json.dumps(item["description"], ensure_ascii=False))
        if item["links"]:
            lines.append("      links:")
            for link in item["links"]:
                lines.append("        - name: " + json.dumps(link["name"], ensure_ascii=False))
                lines.append("          url: " + json.dumps(link["url"], ensure_ascii=False))
    return lines


def main(argv):
    if len(argv) not in (3, 4):
        sys.exit("usage: chart-changes.py MAJOR.MINOR.PATCH CHART_YAML [CHANGELOG]")
    version, chart = argv[1], argv[2]
    changelog = argv[3] if len(argv) == 4 else "CHANGELOG.md"
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        sys.exit("chart-changes: %r is not a MAJOR.MINOR.PATCH version" % version)
    with open(chart, encoding="utf-8") as handle:
        text = handle.read().splitlines()
    if any(line.strip().startswith(ANNOTATION + ":") for line in text):
        sys.exit("chart-changes: %s has %s already; CHANGELOG.md is where the changes are written" % (chart, ANNOTATION))
    home = next((line.split(":", 1)[1].strip() for line in text if line.startswith("home:")), "")
    if not home.startswith("https://"):
        sys.exit("chart-changes: %s has no https home to make links into the repository from" % chart)
    if "annotations:" not in text:
        sys.exit("chart-changes: %s has no annotations block" % chart)
    at = text.index("annotations:") + 1
    text[at:at] = annotation(changes(section(changelog, version), home.rstrip("/")))
    with open(chart, "w", encoding="utf-8") as handle:
        handle.write("\n".join(text) + "\n")


if __name__ == "__main__":
    main(sys.argv)
