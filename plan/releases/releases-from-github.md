---
title: Releases from GitHub
tags: []
created: 2026-12-23
updated: 2026-12-23
status: active
next_step: Step 1, find a way to build the Mac files that does not wait for a runner.
---
# Releases from GitHub

## Goal

The user can release from a phone, by starting one workflow with a version number. `make release` on a Mac keeps working.

## What happened

- v0.1.1: the workflow ran while a local release was already published, and failed because its files existed. The build
  itself worked.
- v0.1.5: no Mac runner took the job (run 51438734871). GitHub gave up after 15 minutes, with "The job was not acquired
  by Runner of type hosted even after multiple attempts". The files were added about two hours later.
- For v0.1.5 the release was published before its files existed. Until they were there, "latest" pointed to an empty release,
  and the setup script of a new cloud session would have skipped installing `ase`.

## Approach

- **The version is an input** of the workflow. It checks that the version is new and that CI passed on `main`, builds
  everything, and only then creates the tag and publishes. A failed build leaves nothing behind.
- **The release is a draft until all files are uploaded**, for `make release` too, so that "latest" always has files.
- **No waiting for a scarce runner.** `ase` already builds for macOS on Linux. `ase-link` is the obstacle: it uses Apple's
  frameworks. Try these in order and take the first that works:
  1. Another Mac runner label than `macos-latest`. Its error named arm64 runners.
  2. Building `ase-link` for macOS on Linux without Apple's SDK. Do not download a copy of the SDK: Apple's license
     limits it to Apple computers.
  3. GitHub builds only the Linux files, and the Mac files stay with `make release`. Ask the user before choosing this.

## Constraints from the user

- No tests on macOS in CI, and one job rather than several that set up the same things.
- Simple is better than complete.

## Steps

1. Find out how to build the Mac files, with a run that publishes nothing.
2. Change the workflow and `.goreleaser.yaml`, and describe it in the README. Open a pull request.
3. The next real release, started by the user, tests it.

Publishing a release or creating a tag needs the user's own approval each time.
