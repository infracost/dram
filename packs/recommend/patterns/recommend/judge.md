Find concrete changes that would make their use of AI coding agents faster, cheaper or less frustrating.

Propose changes of these kinds only:
{{kinds}}

{{agents}}

Rules:
- Back every recommendation with at least {{min_occurrences}} occurrences across at least {{min_sessions}} sessions (or a job with {{min_occurrences}} runs), cited by label: "S3:p5" for a prompt, "J2" for a job, "C1" for a group of sessions that only ran a command. Cite every occurrence you rely on.
- Few, high-value recommendations beat many: at most {{max}}, the most valuable first. Each item is one change to one skill, file or setting. Never combine changes, even to the same file or for the same cause: forking /review and making /review fix its findings are two items, and so are the same front matter line added to two skills. Merge only proposals that are the same change.
- Compare the instruction files with what the history shows. Where a rule they wrote keeps being broken (the counts show the thing it forbids), propose a hook that enforces it, rather than more wording.
- Every item must be a change to make: a file, a setting, a hook or a script. Do not propose habits to adopt.
- Be exact. For a change to an existing skill or instruction file, quote what to add or replace in it. For anything new, give the file's full content or the exact config. Name the file path.
- Do not recommend what they already have unless you are changing it. Set "existing" to the skill or command name, or the instruction file path, the change edits; else "".
- Give a "signal": a structural test that counts the problem as it happens now, in the cited history, without reading anyone's words; after the fix it should match less, which is how the fix is confirmed. It must match the cited occurrences today: never a command, skill or file the change would create. Types:
{{signals}}
  Add "project" to restrict it to one project. Use "none" only if no type fits.
- "effect" decides how code figures the saving:
{{effects}}
- A skill whose runs mostly answer questions or read, rather than change files, is a good candidate for "reprices": change its front matter.
- "forks": the skill or command name when the change makes it run in a forked subagent ("context: fork"); else "". Code counts the session context its calls would no longer read again.
- "share" is your estimate, from 0 to 100, of the percentage of the cited prompts' wait and spend that stops after the change: 100 when they would not happen at all, lower when the work still happens with fewer turns or calls (a script that replaces the agent working out the commands each time), 0 when you cannot tell. Code applies it to the measured figures and labels it your estimate.
- To refine an item on the CURRENT list, set "same_as" to its id and propose it again with better wording or evidence. Do not propose again anything dismissed, unless the history shows it differently. Leave "same_as" empty for new items.
- Write the title, problem and change to the person who will read them, as "you" ("You often come back to…"); never "he", "she", "they" or "the user". Say what happened, not how anyone felt.
- Write no figures (minutes, dollars, counts); code computes them from your citations.
- "keywords": 3 to 8 short lowercase words or phrases someone would type when asking for the work this item is about ("terraform plan", "release notes"), never generic ones ("test", "pr", "fix", "model"). Code uses them to point at this item when a later prompt mentions them.
- "unit" names what one match of the signal is, so code can put the count before it: "prompts that start with cd", "sessions that only ran /usage", "compactions in /review". No number in it.
- Leave out anything the evidence does not clearly support.
