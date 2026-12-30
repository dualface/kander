# Notarizing macOS releases

This workflow applies to new stable releases and prereleases. Do not use it to change assets, tags or formulas for v2.0.1 or earlier. Those releases have no notarization guarantee. See [release order](development/releases.md) for the GitHub gate and publication steps.

## Prepare lab3

Use the logged-in desktop of `dualface@lab3`. Its login keychain holds the Developer ID Application identity for team `73D5UVY728`. Select an Xcode installation providing `xcrun notarytool` and `xcrun stapler`. The host also needs tmux, codesign, timeout, jq, zip, tar, gzip and shasum, plus network access to Apple's timestamp, notary and ticket services.

Have the account owner configure a named notarytool profile for that team on the desktop. For a new profile, the owner can run `xcrun notarytool store-credentials kander-notary` interactively there. Follow [Apple's instructions for keychain profiles](https://developer.apple.com/documentation/technotes/tn3147-migrating-to-the-latest-notarization-tool). Never put an account password, API key or certificate in the release command, log or environment. The private key and credentials stay on lab3.

On the release machine export the host and the **profile name only**. Replace the example with the configured name. Start it with a letter or digit and use only letters, digits, dots, underscores and hyphens.

```sh
export KANDER_SIGN_HOST=dualface@lab3
export KANDER_NOTARY_PROFILE=kander-notary
scripts/sign-macos.sh --check
```

The script uses the dedicated desktop tmux session `kander-release-sign`. The check signs a temporary probe with a test identifier, checks its timestamp and Hardened Runtime, and authenticates with a read-only `notarytool history` request. It discards the history. A normal release runs this check before creating a tag, even with `--no-test`. A missing tool, inaccessible profile or failed probe stops tagging. A dry run never contacts lab3 or submits software.

## Publish and verify

Only run `scripts/release.sh --skip-tap <tag>` for an authorized release after the [release gate](release-gate.md). Both channels use the following sequence.

1. Verify the original workflow artifact and compare each Darwin archive with the build of the tag before signing with `io.github.dualface.kander`. Local experiments must use a separate `--identifier`. A signing run with a test identifier also submits to Apple and requires authorization.
2. For each of arm64 and amd64, sign and verify both `kander` and `Kander.app` with Hardened Runtime and a secure timestamp. Submit one temporary ZIP containing both. Require a successful command, a submission UUID and an exact JSON status of `Accepted`. Save the per-architecture ID and signed executable SHA-256 from the output with the release record.
3. Staple the app, then create and extract the final `.tar.gz`. Verify both signatures, validate the app ticket, compare the standalone executable with its pre-submission digest and check its notarization online. No code is re-signed. See [install checks](install-and-permissions.md#macos-signature).
4. Check both archives against the transfer hashes from lab3. Only after both succeed does the release script regenerate `checksums.txt` for all six packages, replace the draft attachments, compare the downloads and publish. Homebrew uses the published hashes.

## Recover after failure

The desktop session allows three minutes for preflight and one hour for both packages. Each submission allows 20 minutes for Apple's decision and 25 minutes including upload. A timeout can leave a request processing at Apple. A failed request, invalid response, rejection or failed ticket check stops the run before any draft changes. Use the architecture and submission ID, when available, to inspect the result privately on the desktop with `xcrun notarytool log <id> --keychain-profile kander-notary`. Keep raw diagnostics off shared logs.

After correcting the cause, restore the exports above and run `scripts/release.sh --resume --skip-tap <tag>` for the already pushed tag. An unpublished release starts from the original workflow artifact, signs and submits both architectures again and replaces draft assets only after verification. If the artifact expired, rerun the original build as described in [Releases](development/releases.md). For a published release, resume only compares the six packages with the published checksums. It requires no signing host or profile and makes no changes. Never bypass a failed check by removing quarantine or disabling Gatekeeper.
