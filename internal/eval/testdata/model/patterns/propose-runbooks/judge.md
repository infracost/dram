This pack's own judge prompt. The runner's cases replay a recorded answer, so
it is never sent to a model; it is here because the pack, not the CLI, owns
the words the model would read.

Read the history below and propose at most {{max}} changes that would save
the person repeating themselves. Answer within {{max_wait}}.

Each change is one of these kinds:

{{kinds}}

Propose a change only where the history shows the same work at least
{{min_occurrences}} times across {{min_sessions}} sessions, and name the
check that counts it:

{{signals}}

Cite the prompts the change comes from, and say how code should figure the
saving:

{{effects}}
