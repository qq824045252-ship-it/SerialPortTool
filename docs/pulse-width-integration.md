# Pulse-width detector integration

`internal/app/pulse_width_detector.go` is isolated and is not connected to the scope or UI. It detects high or low pulses on a selected channel, using the timestamps of the first sampled level crossings; bounds are inclusive. Hysteresis qualifies each edge on the opposite side of the threshold. There is no interpolation and timestamps must be strictly increasing. Reception timestamps measure host arrival timing, not necessarily device pulse timing.

Integration requires changes coordinated with the scope owner:

1. Validate polarity, finite threshold and hysteresis, inclusive duration bounds, selected channel and capture settings before arming. Surface validation errors in the native UI. Instantiate one detector per armed scope; feed every accepted trigger-channel sample with the same effective timestamp used for the captured frame, including fixed-interval timing.
2. Reset on missing/nonfinite values, known data gaps, pause/resume, disconnection, rearm, mode or timing changes. The caller must explicitly identify gaps; a fixed sample interval alone cannot prove continuity. Invalid or non-increasing timestamps also reset the detector.
3. A match occurs on the **closing** edge. Treat that frame as the trigger frame, and retain `pre` frames before it and `post` afterward. The pulse start can already have fallen out of the ring; if the UI promises to show the entire pulse, validate available duration and capture history or report insufficient capture length rather than implying otherwise. Existing early-trigger behavior can yield fewer than `pre` frames; report this if full history is required.
4. Preserve single/normal/auto capture and rearming semantics, including auto timeout display. Decide whether an unfinished pulse should survive continuous-mode publication; reset when acquisition continuity is broken. Keep the detector processing all samples, not only displayed frames.
5. Add scope integration tests for gap, boundary length, pause/reconnect, mode switching and auto timeout, and native UI tests at 1120×760. Verify with real hardware separately. The isolated detector tests do not establish those behaviors.
