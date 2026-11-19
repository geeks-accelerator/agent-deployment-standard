package repo

import (
	"strings"
	"testing"
)

const ciYAML = `name: CI

on:
  push:
    branches: [main]
    paths-ignore: ["docs/**", "**/*.md"]
  pull_request:
  schedule:
    - cron: "17 6 * * 1"

concurrency:
  group: ${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: true

permissions:
  contents: read

jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@v7
      - uses: some-org/some-action@0123456789abcdef0123456789abcdef01234567
  e2e:
    runs-on: [macos-latest]
    steps:
      - uses: actions/setup-node@v7
`

func TestParseWorkflow(t *testing.T) {
	w := parseWorkflow(".github/workflows/ci.yml", ciYAML)
	if !w.OnPush || !w.PushBranches || !w.PushPathsFilter || !w.PushIgnoresDocs || !w.OnPullRequest {
		t.Errorf("triggers: %+v", w)
	}
	if strings.Join(w.Schedules, ",") != "17 6 * * 1" || !w.CancelInProgress || !w.Permissions {
		t.Errorf("schedule/concurrency/permissions: %+v", w)
	}
	if w.Jobs != 2 || w.JobsWithTimeout != 1 || strings.Join(w.RunsOn, ",") != "ubuntu-latest,macos-latest" {
		t.Errorf("jobs: %+v", w)
	}
	if len(w.Uses) != 3 || w.IDTokenWrite || w.Release {
		t.Errorf("uses/id-token/release: %+v", w)
	}
}

func TestParseWorkflowInlineAndBare(t *testing.T) {
	w := parseWorkflow(".github/workflows/release.yml", "on: [push, workflow_dispatch]\njobs:\n  publish:\n    runs-on: ubuntu-latest\n    permissions:\n      id-token: write\n")
	if !w.OnPush || w.PushBranches || w.PushPathsFilter || !w.Release || !w.IDTokenWrite || !w.Permissions || w.Jobs != 1 {
		t.Errorf("inline: %+v", w)
	}
	w = parseWorkflow("x.yml", "\"on\":\n  push:\n    paths:\n      - src/**\njobs:\n  a:\n    runs-on: ubuntu-latest\n")
	if !w.OnPush || !w.PushPathsFilter || !w.PushIgnoresDocs || w.Permissions {
		t.Errorf("quoted on, positive paths: %+v", w)
	}
}

func TestParseDependabot(t *testing.T) {
	es := parseDependabot(`version: 2
updates:
  - package-ecosystem: npm
    directory: /
  - package-ecosystem: "npm"
    directories:
      - "/.railway"
      - /apps/web
    schedule:
      interval: weekly
  - package-ecosystem: github-actions
    directory: "/"
`)
	got := []string{}
	for _, e := range es {
		got = append(got, e.Ecosystem+"="+strings.Join(e.Directories, "+"))
	}
	if strings.Join(got, " ") != "npm=/ npm=/.railway+/apps/web github-actions=/" {
		t.Errorf("dependabot = %v", got)
	}
}
