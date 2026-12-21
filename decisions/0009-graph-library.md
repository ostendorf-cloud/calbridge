---
status: accepted
date: 2026-12-21
---

# 0009 The library of the connections graph

## Context

The connections view draws the calendars of an organization as boxes, grouped by provider and account, and every connection as an arrow. A person selects an arrow to edit it. The same connections are in a list, so the canvas is a convenience and never the only way. The view has to work on a phone, with a keyboard and in both themes. The page chunk, with the library, may take at most 100 kB gzip.

## Options

- **Vue Flow.** The plan named `@vue-flow/core`. Its last release, 1.48.2, is marked deprecated in the registry: the project moved to `@xyflow/vue`, which keeps the model of nodes, edges and custom components, and is at 2.1.0. Both are MIT. Chosen: `@xyflow/vue` 2.1.0, the maintained successor of the library the plan named. The old package would take a migration in the first update.
- **A fixed SVG drawn by the app.** The layout function is ours in both cases. The SVG needs our own pan, zoom, pinch and arrow routing, and it has no dependency. Not chosen: the prototype below shows the library meets every limit, so the code for panning and zooming is not worth writing.

## Measurements

The prototype is the real page, built with `nuxt generate`, with the fixture graph of the mock API (3 accounts, 8 calendars, 6 connections), one custom node for calendars, one custom group node for accounts and one custom edge.

| Criterion | Result |
|---|---|
| Page chunk of the view, with the library and the components | 231 kB, 72.0 kB gzip, and 2.3 kB gzip of CSS. The limit is 100 kB gzip. Pass. |
| Custom nodes and edges with our components | Pass. A node and an edge are Vue components that use the UI library, the tokens and `lucide` icons. |
| Pan and zoom by touch | Pass in Chromium with the device Pixel 7 at 360 px width: a one-finger drag moved the viewport, a two-finger pinch zoomed to the maximum of 1.5. No real phone was available, so this is not tested on a device. |
| Usable at 360 px | The canvas fits and the page does not scroll sideways. A phone shows the list by default, so the canvas is secondary there. |
| Keyboard | The boxes are read-only and not focusable. The label of an arrow is a button in the label layer of the library, so every connection is in the tab order and opens with Enter. The zoom buttons are ours and have labels. |
| `prefers-reduced-motion` | The animated edges of the library stop with a media query in the component. |
| Light and dark theme | Pass. Boxes, arrows and markers use the color tokens, and the accessibility scan finds nothing in both themes. The attribution link of the library needed token colors for its contrast. |

## Decision

**The graph uses `@xyflow/vue`, pinned to 2.1.0.** The canvas is read-only: no arrow is drawn on it, a box does not move, wheel scrolling scrolls the page and zoom is by button or pinch. The positions come from `buildGraph` in `app/utils/connection-graph.ts`: one column for each provider, in it one group for each account, in it the calendars by name. The library lays out nothing.

**Arrows between two calendars of one column leave and arrive on the right side** and bend out of the column. Opposite connections bend differently, so they do not overlap.

## Consequences

- The label of an arrow is a button whose accessible name starts with its visible words, as the scan for the label in the name needs.
- A graph with many connections between the same two columns gets crowded in the gap, because the labels sit on the arrows. The list is the answer for that today. A later change can move the labels or group parallel arrows.
- The library draws a small attribution link. It stays.
- A change of the library keeps `buildGraph`, the tests of it and the list. Only the three components of the canvas change.
