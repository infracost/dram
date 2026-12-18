These fixtures hold the session side of each case: the prompts, the tool
calls and the working directory the scenario describes.

They are incomplete. This pattern's `cost-of-choice` check is `price_lookup`,
which this build does not run, so every case here is reported unevaluable.
The edit calls also carry only `file_path`, so `repo_file_matches` reads
nothing from them.

When `price_lookup` lands: add what each edit wrote (`old_string` and
`new_string`, or `content`) to each fixture, as `docs/pack-schema.md`
describes. Then run `dram pack eval packs/iac` and check that each case
reaches the stage its line in `../cases.jsonl` declares.
