# LiteCP maintainer guide

## Develop locally

Run commands from the repository root. The documentation reorganization was verified with Go 1.24.5. Use Python 3 for the backend tests that call installer and snapshot helpers, and Node.js for frontend tests. The installed panel uses Go and embedded browser assets.

```bash
export LITECP_DATA_DIR="$PWD/.data"
export LITECP_ADMIN_PASSWORD='local-development-password'
go run . init --username admin
unset LITECP_ADMIN_PASSWORD
go run .
```

Open `http://127.0.0.1:9090/?demo=1` for the local demo. Use an isolated development environment for installed-server tests. The source package is at the repository root. The panel UI is in [web](../web/), service and runtime files are in [deploy](../deploy/), and installer and updater helpers are in [scripts](../scripts/).

## Before opening a PR

1. Validate README and documentation links, including relative links to images and archives. Keep published administration guides at their existing paths.
2. Test the backend and frontend from the repository root. Run shell syntax checks on installer and updater entry points.

   ```bash
   go test ./...
   node --test scripts/*.test.cjs web/*.test.cjs
   for script in scripts/bootstrap-install.sh scripts/install.sh scripts/update-panel.sh; do
     bash -n "$script" || exit
   done
   ```

3. Build the Linux executable from the exact source revision under review. Check the archive if the change affects installation, updates, or embedded assets.
4. Use a disposable supported VPS to smoke-test installer or updater changes. Verify a fresh sign-in, an update from the prior supported release, and a rollback when update recovery changes. Check that a hosted site still responds during the update.

Browser QA helpers use ignored `output/qa/` subfolders by default. Put dated evidence in the [archive](archive/README.md) when it needs to be retained in Git.

## Source archives

The public launcher retrieves a GitHub source archive for `main`. The panel updater retrieves the source archive for the chosen stable release tag. Both build from the source root. Preserve the relative paths of the Go package, `web/`, `deploy/`, and installer and service helpers in `scripts/`. Check every `//go:embed` path against the contents of the extracted archive.

For a separately assembled offline bundle, verify its checksum and build it from a clean extraction before distribution. The current [Windows packaging script](../scripts/package-source.ps1) omits the embedded root file `api_action_catalog.json`. Verify that this file and every other build input are present in any offline bundle you distribute.

## Publish a release

1. Follow the repository’s versioning process for a release and review the release changes independently of documentation edits. Use [GitHub Releases](https://github.com/itsmejeeban/LiteCP/releases) for published versions and release notes.
2. Verify the tag points to the tested commit, then check that the tagged source archive builds and an installed panel can discover the stable release.
3. Verify that the panel starts and shows the new version on your test server. Check hosted sites and any affected services before deploying to production.

`update.bat` can publish and deploy. Run it only when those actions are intended. [Publishing recovery](github-publish-recovery.md)
