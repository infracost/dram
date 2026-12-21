# Guide: Mind the cache

1. Show the person the session with the most avoidable rebuilds, and when
   each happened.
2. Ask whether the breaks were planned. If they were, suggest a handoff note
   and a fresh session for the next break.
3. If a rebuild came from a model switch, suggest choosing the model when the
   session starts, or handing the work to a subagent on the other model.

## Limits

- A case is a session with model calls that were read for cache rebuilds.
  A session with none, such as one with no usage records, is not counted. A
  subagent session is not counted on its own.
- Only `idle` and `model_switch` rebuilds count. A rebuild the logs do not
  explain, such as an early eviction, is `other` and is not counted.
- The bar is 3 avoidable rebuilds in one session. One long break in a day is
  normal and does not fire.
