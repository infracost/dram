These fixtures hold the session side of each case: the prompts, the tool
calls and the working directory the scenario describes.

They are incomplete. This pattern is gated on `repo_file_matches`, and some
of its checks read repository file contents and diffs. A collected history
carries sessions, evidence and usage, and no file contents at all, so the
part of each case that turns on what is in a `.tf` file has nowhere to live
yet. Every case here is reported unevaluable until those blocks land and
define what they read.

When they do: add the file side to each fixture, then run
`dram pack eval packs/iac` and check that each case reaches the
stage its line in `../cases.jsonl` declares.
