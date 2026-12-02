# Desktop interaction latency

Run a separate Desktop process with `FENNEC_DESKTOP_SHOT_BACKGROUND=1` and
`FENNEC_DESKTOP_SHOT=/tmp/fen518/current.png`, plus
`FENNEC_DESKTOP_BACKGROUND_FRAMES=/tmp/fen518/frames.json`. It uses the real daemon and board,
does not activate the window, and does not save channel drafts, read markers,
or the selected project over the foreground window's saved state. Create the
parent directory first. Stop only the process you started after measuring.

The repeatable runner exercises the same route and send handlers as the UI:

```sh
go run ./scripts/desktop-interaction-bench \
  -shot /tmp/fen518/current.png \
  -background-frames /tmp/fen518/frames.json \
  -project PROJECT_ID -other-project OTHER_PROJECT_ID \
  -send-project BENCHMARK_PROJECT_ID -source SOURCE_SHA \
  -output /tmp/fen518/results.json
```

The send destination receives ten actual messages. Use a task-owned project;
the runner never deletes messages or projects. Channel opens start from project
settings; switches alternate between two warmed real projects. The report
retains all samples, their cache status, median, worst value, and screenshots.
Missing results, timeouts, incomplete sample counts, and any sample over 200 ms
exit nonzero. This is a warm interaction baseline, not a cold-start benchmark.
The opt-in frame driver supplies AppKit callbacks at 60 Hz while testing; an
occluded window otherwise stops receiving display-link callbacks. It does not
activate the window or change the normal app's idle behavior. Do not compare
native occluded-window scheduling delays with this controlled rendering baseline.
Hold the existing development install lock for the run so a concurrent install
cannot restart the daemon; retain build IDs before and after measurement.

For manually dispatched actions, set `FENNEC_DESKTOP_INTERACTION_LOG` to a JSONL
path before launching Desktop. Instrumentation is opt-in; no new timer, network
read, or daemon polling is introduced. Existing Grok transitions are unchanged.

Timing starts at UI action dispatch and ends after a non-clipped message row
has painted and the CPU finishes that frame. Sending selects the new optimistic
bubble, not an old row or a network receipt. Opening waits for loaded content;
the loading indicator does not qualify. Cached row painting is remembered for
the current action: later frames can replay the cached scene without executing
its paint callback again. Visibility is evaluated at the root frame boundary,
including on replay frames. Project fades must exceed 10% opacity
and initial channel reveal must have run for at least 50 ms. Physical input
delivery, GPU completion, display scanout, and network confirmation are outside
this boundary. A screenshot taken after each operation is evidence of the final
view, not a timestamp of its first displayed pixel.

Record the Desktop commit, installed daemon build ID, client hardware/location/
network, server provider/region/zone, measurement time, and concurrent load next
to the JSON report. Unknown fields must remain explicitly unknown. Do not
present this local rendering measurement as cloud round-trip latency.
