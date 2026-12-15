# Infrastructure as code pack

A development vehicle, not a shipped pack. It is the second pack the format was
sized on, and it is here because it exercises the parts `packs/recommend` does
not: `applies_to`, code-only detection, `moments`, `featured`, `status: preview`,
milestones, outcomes, `guide.md`, an announcement and a pack-supplied section.

It is not built into the binary. `packs/embed.go` names `recommend` and nothing
else. Load it with `dram pack show --dir packs/iac`.

It is not evidence for detection quality. `terraform apply` appears in 48 of
1,943 sessions on the most Terraform-heavy machine available, 2.5%. The core
pack's code-checked patterns sit in the 77-93% band and are what detection
should be tuned on.

## What changed on the way in

The pack was written before three decisions and was updated to match them:

- `plugin.accent`, `plugin.announcement` and `plugin.pane_section` became
  `accent`, `announcement` and `section`. A pack names a purpose, never a
  surface.
- `copy.yaml` became `text.yaml`, and `band` in it became `interrupt`.
- `check: <name>` became `block: <name>`, and `applies_to` took the same shape
  as a check, so one keyword names a block everywhere.

## What is not here

`destroy-needs-a-human` and the pack-level `reuses` list are in
`internal/pack/testdata/iac-reuse/`. They reuse `core/guard-destructive` and
`core/scope-permissions`, which no pack in this repository defines, so they
cannot load here. Their ids were also renamed from `core/` to `infracost/`:
under `org/name`, `core` reads as an organization, and one we do not own.
