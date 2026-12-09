# stageproof/index

Nightly upgrade reports for public Helm charts. Each report is produced by the pinned Stageproof release, `v0.8.0`, checked against the chart's default values.

These reports are chart defaults only. Run Stageproof with your values files before you treat a result as a check of your cluster. Nothing here is a verdict on a cluster the index has not seen.

The site is `https://stageproof.github.io/index/`. That address is `site.BaseURL` in the Go module. Badge images that need a query string are served at `site.BadgeWorkerURL`, because GitHub Pages cannot route that query.

## Layout

`charts.yaml` is the curated chart list. `cmd/discover` writes a candidate list from Artifact Hub. `cmd/build` reads that list, chooses stable version pairs, and writes `data/v1/`.

`data/` is CC BY 4.0. See [DATA-LICENSE](DATA-LICENSE). The Go code is Apache-2.0. Security reports go to [stageproof/stageproof](https://github.com/stageproof/stageproof/security). See [SECURITY.md](SECURITY.md).

## Commands

```bash
go run ./cmd/discover -n 300 -o charts.yaml
go run ./cmd/build -charts charts.yaml -o data
```

`cmd/build` downloads `stageproof` `v0.8.0` from the GitHub release and checks its SHA-256. It does not build the Stageproof `main` branch. Chart archives stay in a local cache and are not committed. A chart whose repository cannot be read is recorded in `data/v1/index.json` and the build continues with the next chart.

The curated list currently expands to about 20,000 stable pairs. That history is committed under `data/`. The nightly workflow (`.github/workflows/build.yml`, `17 4 * * *` UTC, plus `workflow_dispatch`) builds the newest pair of each chart on Kubernetes 1.35, with the API server on. For a chart whose newest version changed, it also checks the jump to that version from each of the newest 20 stable versions. A manual run can set `release_jumps` to another count, or to `0` to check only the newest adjacent pair. It commits new and updated JSON files under `data/v1/` back to `main`, and it rewrites `REPORT.md` from those files in the same commit. It does not commit chart archives. Older report files stay, and the catalog counts every report in that chart directory. Leave `-max-pairs` unset to build every pair the current window lists. Chart manifest and blob requests to Docker Hub (`registry-1.docker.io`) run one at a time, with a one-second pause between them. Other registries are unchanged. A 429 still fails that pair and is counted in `failed`.

`-recheck` also runs pair files already stored for that chart when `stageproof_version` is not the pinned release, including files the window no longer lists. A file already at the pin, with the same chart hashes and the requested minors, is left as it is. A stored pair whose chart version is no longer in the repository index stays as it is, because that chart cannot be fetched. `cmd/report` lists those version strings under "Chart versions absent from the upstream index". It does not delete the files. `-shard i/n` keeps charts whose place in the id-sorted list modulo n is i. `-list-shard i/n` prints those `repo_name/chart` paths and exits. `-catalog` rewrites `data/v1/index.json` from the pair files on disk and does not run Stageproof.

`.github/workflows/rebuild.yml` is `workflow_dispatch` only. It runs 64 shards on Kubernetes 1.35, each shard uploads only its own chart directories, and one later job checks that every file is `data/v1/**/*.json`, rewrites the catalog, regenerates `REPORT.md`, and commits. It does not publish the site. The nightly schedule is unchanged. A repository that stamps one `created` day on every version stays inside the 24-month window, and files already stored are kept.

`REPORT.md` leads with the newest adjacent upgrade on the Kubernetes minor stored in the files, then the listed and reported chart counts, then blocked pairs split into a removed API, a chart-defaults render problem, an upgrade hazard, or more than one of those. Each rule's example is the stored pair with the newest target version. The accuracy lines are copied from `internal/census/accuracy.json`, which is `docs/accuracy.md` in `stageproof/stageproof` at commit `c3ec5b051d568f1a41081628d2c591bed54c39be`. Regenerate the report with:

```bash
go run ./cmd/report -data data
```

`cmd/presets` writes the Renovate preset `default.json` from `charts.yaml`. HTTP rules match the chart name and the repository URL, with a trailing slash removed. A chart name that has more than one HTTP repository includes that URL in the rule description. OCI rules match the Docker `packageName`, the catalog URL without `oci://`.

```bash
go run ./cmd/presets -charts charts.yaml -o default.json
```

## Site

`cmd/site` reads `data/v1/` and writes the HTML pages and the JSON API. The nightly workflow runs it after `cmd/build` and uploads the files for GitHub Pages. A push to `main` does not publish a site, and the generated files are not committed.

```bash
go run ./cmd/site -data data -o site
```

`-o` defaults to `site` and replaces that directory. `.` and `/` are refused.

Pages, relative to the site root:

- `/` shows how many charts are listed and how many have a stored report, plus the upgrade and blocked totals, links to charts whose newest step is blocked, and three steps for using the index (find a chart, read an upgrade, check your values).
- `/charts/` lists every chart in the HTML. Columns are the newest version (`unknown` when the catalog has none), the newest step (`blocked`, `not checked`, `no blocking finding`, or `none`), the number of upgrades checked, and the historical blocked count. `/assets/site.js` filters the list as you type and shows how many charts match. There is no search server and no analytics.
- `/chart/<repo>/<chart>/` opens with the newest version and the upgrade and blocked counts. It then shows the newest adjacent upgrade, the step-by-step upgrades, the jumps to the newest version, and all versions in a collapsed list. A version filter appears when there are more than 20 steps. `not checked` is not shown as a pass. When that newest step was not checked, the page quotes the chart's own failure, such as a required value or a configuration check. The upstream repository, homepage, and release notes are links when the URL starts with `http://` or `https://`.
- `/values/` compares a `values.yaml` you paste or load locally with one stored upgrade. The file stays in the browser. One chart field searches by repository or chart name and shows matches in a list (arrow keys and Enter work). "Version you run now" and "Version you upgrade to" list only pairs stored in this index, defaulting to the newest release against the previous one. A target is tagged `newest` when it is the chart's newest version and `skips versions` when the pair is not adjacent. Backtick spans in finding messages are shown as code, and the full `stageproof check` command is printed one flag per line. The page reads key paths only and matches them to values findings already in that report (changed defaults, new required keys, and any dropped or renamed keys). It does not upload the file and it does not run Helm.
- `/upgrade/<repo>/<chart>/<from>/<to>/` leads with one verdict (`Blocked`, `Not checked`, or `No blocking finding`) and the Kubernetes minors it covers, then the result for each minor. When a check failed, or the result is `NOT CHECKED`, the page lists those checks. A pair that was not checked says "This pair could not be checked with chart defaults." It does not say there was no blocking finding. Blocking findings, warnings, and "Good to know" (info findings) follow; each finding shows its message, severity, and rule id, with backtick spans shown as code. "Check it with your values" then prints: "Checked with chart defaults only. Your own values can change the result." It links to `/values/` for that pair and shows the `reproduce_command` one flag per line with a Copy button. The release notes, a link that opens a Stageproof bug report with the repository, chart, versions, and Stageproof version filled in, and the JSON file for the pair follow.
- `/api/` documents the files. `/api/v1/index.json` is a byte copy of the catalog. `/api/v1/chart/<repo>/<chart>.json` lists the stored version pairs for one chart. `/api/v1/upgrade/<repo>/<chart>/<from>/<to>.json` is a byte copy of that pair.
- `/sitemap.xml` lists `/charts/`, `/values/`, chart pages that have an upgrade report, and adjacent upgrades. A page that skips a version, and a chart page with no report, are marked `noindex` and left out of the sitemap.
- `/badge/<repo>/<chart>/<from>/<to>.svg` is one factual image for that indexed pair. The text is `no blocking finding (defaults)`, `not checked`, or the blocking finding (`removed K8s API`, `CRD schema break`, `3 value keys removed`, or the finding's first sentence). These reports are chart defaults only.
- `/badge/registries.json` maps a Helm repository URL, without a trailing slash, and a chart name to `repo_name`. `/badge/not-indexed.svg` is the image for a pair this catalog does not have. Its text is `not indexed`.

A Renovate pull request requests `/badge.svg?chart=&from=&registry=&to=`. `chart` is the Helm chart name. For an HTTP Helm pull request that name is `depName`, and `registry` is the repository URL passed through `prBodyDefinitions`. GitHub Pages cannot choose a file from that query, and a missing file is HTTP 404 HTML. `worker/` answers the query at `https://stageproof-index-badges.stageproof.workers.dev/badge.svg`. It serves the generated SVG when the registry and chart are in `registries.json` and that pair file exists. Otherwise it returns HTTP 200 `image/svg+xml`. A chart the catalog does not have says `not indexed`. A chart it has, without that exact pair, says `pair not indexed`. `GET` and `HEAD` are the only methods. The image response sends `X-Content-Type-Options: nosniff` and a content security policy of `default-src 'none'; style-src 'unsafe-inline'`. A fetched SVG is reused for 300 seconds. A push to `main` does not deploy the worker. `worker/README.md` has the deploy command and the six checks. The SVG files are published with the site. A chart the catalog does not have answers `not indexed`. A known chart without that pair answers `pair not indexed`. The live worker shows the new pair text only after `Deploy worker` runs.

The index and `https://stageproof.github.io/stageproof/` are one site. Every page has the product site's single header row with the same links in the same order (Overview, Docs, Charts, Check values, Security, Roadmap) and the product site's footer. Charts is marked current on the home, chart list, chart, and upgrade pages, and Check values on `/values/`. Every page opens with the same hero layout as the product pages. `internal/site/header.go` defines the header (`ProductNav()`) and the footer (`FooterNav()`). `TestEveryPageHasTheProductHeader` checks the generated pages. The `product-header` CI job runs `TestHeaderMatchesTheLiveProductSite`, which fetches the five product pages and fails when their header or footer links differ from `ProductNav()` or `FooterNav()`. A change to the product nav or footer therefore has to be deployed first, then made here. Locally it runs only with `STAGEPROOF_CHECK_PRODUCT_NAV=1`.

The light and dark theme is stored in `localStorage` under `stageproof-theme`. The product site uses the same key, and both sites share the `stageproof.github.io` origin, so a choice on one site carries over to the other. `/assets/site.js` sets the theme before the page paints and wires the theme and menu buttons, the list filters, and the Copy buttons. It is a file with an `integrity` hash, so `/values/` keeps a policy that allows no inline script. Inter, Space Grotesk, and JetBrains Mono are served from `/assets/fonts/` under the SIL Open Font License (`/assets/fonts/LICENSE.txt`). No page loads Google Fonts.

HTML links start with `/index` because GitHub Pages serves this repository at `https://stageproof.github.io/index/`.
