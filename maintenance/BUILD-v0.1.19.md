# SUB6 0.1.19 distribution

Use the [distribution procedure](BUILD-v0.1.12.md) on the release commit.
Run `python3 maintenance/package-distribution.py --output /tmp/sub6-0.1.19-dist`
in a clean checkout. The binary, runtime archive, source archive and image
identify the exact commit in `build-info.json`. Verify every asset against
`checksums.txt`. See the [upgrade guide](UPGRADE-v0.1.19.md) for compatibility
and the [validation repair](2026-11-29-v0.1.19-validation-repair.md) for the
additional account probe and concurrency checks.
