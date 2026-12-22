# Blue Current fork builds

The **Fork CI and images** workflow tests pull requests against `main`. A push to `main`, or a manual run on `main`, runs Go vet, tests, and PostgreSQL 16 migrations before publishing `linux/amd64` to `ghcr.io/blue-current-solutions/librarium-api:git-<full-commit-sha>`. Pull requests do not publish images.

For a manual build, or if a push has no run in the Actions tab, open **Actions → Fork CI and images → Run workflow**, select `main`, and confirm the run shows the intended commit. The publish job summary records the `image@sha256:…` pin. Use the digest, not a moving tag, in Compose. The package uses the organization's registry access settings; a private package requires authenticated pull access.

This workflow does not deploy to the homelab. Deploy the API and web as a tested pair with their exact digest pins. Keep the previous Compose configuration and verify app data backups before switching. Update `BASE_VERSION` in the workflow when adopting a new upstream release.
