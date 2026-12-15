The fixture's judge prompt. The tests supply the proposals directly, so this is
never sent to a model; it is here because a propose block must name a prompt
that holds everything the CLI fills in.

Propose at most {{max}} changes, each of a kind below, from the last
{{max_wait}} of history.

{{kinds}}

A change needs {{min_occurrences}} occurrences across {{min_sessions}}
sessions, and names one of these checks as its structural test:

{{signals}}

Each change says how code figures its saving:

{{effects}}
