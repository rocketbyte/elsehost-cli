## Why

Projects that aren't dockerized, especially monorepos, ran as one container
per app. Each container installed the workspace's dependencies, the task
runner (Nx or Turborepo) saw only one app, shared libraries were built per
app, and a dedicated install task had to run first. Developers don't run
their projects that way on their own computers: they run every app side by
side in one environment. Running Docker inside a container instead would
need privileged containers and lose the server's image cache.

## What Changes

- A script service can declare `processes` (named commands) instead of
  `script`. They run side by side in one container, a sandbox, with output
  labeled by process. A process that exits restarts on its own with backoff,
  in its own session so that everything it started stops with it.
- Detection drafts one sandbox per toolchain for apps without a Dockerfile:
  one install, library builds in `before`, the newest requested image
  version (marked as a guess when they differ), each app as a process with
  its folder and differing settings, and the union of ports and supporting
  services. Dockerfile apps and databases stay separate services, as
  siblings on the server's Docker, not nested.
- `offload init --separate-services` and `offload detect
  --separate-services` draft a service per app, as before.
- Local ports count as in use when they're taken on either loopback
  address, so a dev server on `[::1]` isn't shadowed by a forward.

## Impact

- `proprietary/pkg/manifest`, `proprietary/pkg/stack` (Compose output and
  the entrypoint's supervisor), `proprietary/pkg/detect` (sandbox drafting),
  `proprietary/pkg/doctor`, and `proprietary/cmd/offloadcli` (flag, text and
  JSON output).
- Existing manifests keep working unchanged.
