# Contributing

Run the checks listed in [AGENTS.md](AGENTS.md) before opening a pull request.

## Releasing

Every release is a GitHub release, and the release workflows create the tag.
Do not push a version tag by hand. Do not publish a draft release from the
GitHub UI.

The version comes from the `ClientVersion` constant in `handler/handler.go`. The
connector sends it to Temporal in the `client-version` header. The tag is `v`
followed by that value, so `ClientVersion = "0.2.0"` releases as `v0.2.0`.

1. Bump `ClientVersion` in a pull request and merge it. CI checks that it is a
   valid semantic version.
2. Run the **Prepare release** workflow. Its `ref` input is a branch or commit
   SHA and defaults to `main`. The workflow creates a draft release for the tag
   `v` plus `ClientVersion`, with generated notes, and creates no tag. It fails
   if that version already has a tag, a release, or a draft.
3. Edit the draft's notes in the GitHub UI if needed.
4. Run the **Publish release** workflow with the same `ref`. It resolves `ref`
   to one commit and runs the CI checks on that commit. It then publishes the
   draft, which creates the tag on that commit.

If `ref` moves between steps 2 and 4, **Publish release** tags the commit it
resolved and checked. That commit must still have the same `ClientVersion`. The
generated notes omit commits merged after step 2, so edit the draft if that
matters. To release a different version, bump `ClientVersion` and delete the old
draft.

The **Release tag guard** workflow runs when someone other than the release
workflows pushes a `v*` tag or publishes a release. It fails if any of these
hold:

- The tag does not match `ClientVersion`.
- The tag is not on `main` or a `release/*` maintenance branch.
- The tag has no published release.
- Someone published the release by hand.

If it fails, delete the tag and the release, then follow the steps above. The
guard reports after the tag exists and cannot prevent it. It does not run for a
tag on a commit that predates the workflow.
