package pagekit

// LocalTimesScript defines localTimes(root). The pages write a moment one
// way, as a <time datetime="…"> in RFC 3339 UTC, which a page without
// JavaScript shows as it is. A page's script calls localTimes on its
// content, after each refresh too, so that every moment reads the same way:
//
//   - a <time> whose text is the moment is shown in the browser's time: the
//     time of day alone when it is today, and with the date otherwise. Its
//     tooltip gives the moment in UTC and how long ago it is, or how long
//     until it;
//   - a <time class="ago">, whose text says how long ago the moment was, as
//     the server wrote it, keeps its text. Its tooltip gives the moment in
//     the browser's time and in UTC, after its data-note when it has one;
//   - an element with data-at, a strip's mark, has the moment that begins
//     its tooltip written in the browser's time, followed by UTC. So does
//     an SVG <title> with data-at, whose text is its parent's tooltip, as
//     a line's of the allocator's diagram.
//
// How long ago is written as the pages write a duration (Duration): whole
// seconds, minutes and hours, such as 1h2m, and 0s for none.
//
// It is text for a page's own script, inside the function that the script
// runs in, so it adds nothing to the page's global names.
var LocalTimesScript = pageFile("local-times.js")
