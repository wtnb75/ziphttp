# CI Shipped Configuration Tests Implementation Plan

> **For agentic workers:** implement this plan task-by-task (superpowers:executing-plans).

**Goal:** CI tests the configurations that are released: `CGO_ENABLED=0`, default and `otel`.

**Architecture:** Tag the test that assumes a non-otel build, then change only this repository's workflows. The shared `wtnb75/actions/gotest` already has a `tags` input.

**Tech Stack:** Go build tags, GitHub Actions.

**Spec:** `docs/backlog/B-011.md`

## Global Constraints

- Do not change `wtnb75/actions`.
- Keep third-party actions pinned the way the existing workflows pin them.
- No cgo/otel matrix.

## Review Focus

- A release started by a tag when a test fails: `release` must not run.
- The new `tag.yml` test job must not inherit the workflow's `contents: write`.

---

### Task 1: Make `-tags otel` tests pass

**Files:**
- Create: `otel_none_test.go` (`//go:build !otel`)
- Modify: `webserver_test.go` (remove `TestInitOtelUnsupported`)

- [ ] Run `CGO_ENABLED=0 go test -tags otel ./...`; expect FAIL in `TestInitOtelUnsupported`.
- [ ] Move `TestInitOtelUnsupported` unchanged into `otel_none_test.go`.
- [ ] Run `CGO_ENABLED=0 go test ./...` and `CGO_ENABLED=0 go test -tags otel ./...`; expect PASS.

### Task 2: Workflows

**Files:**
- Modify: `.github/workflows/branch.yml`, `main.yml`, `tag.yml`

- [ ] `branch.yml` job `test` and `main.yml` job `build`: add `env: CGO_ENABLED: "0"` and `with: tags: otel` on `gotest@v1` (keep `html-output-dir` in `main.yml`).
- [ ] `tag.yml`: add job `test` (`permissions: contents: read`, same env, checkout, `golang@v1`, `gotest@v1` with `tags: otel`); add `needs: test` to `release`.
- [ ] Parse the three files as YAML and check the env, tags and needs values.
