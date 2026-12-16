# Tablet Core

Use `make test-fast` with native PostgreSQL, Go and Maven. Use the GitHub Actions registry workflow to verify main.


## Local test execution

Do not start or use Docker, Docker Desktop, Docker Compose, Podman, or another
container runtime on this laptop. Do not connect to their local API sockets
directly or indirectly, including via Testcontainers, scripts, and IDE tasks.
Apply this rule to any subagent or delegated work using this laptop.

## Fast checks, deep tests and main

- Always run the project's fast checks before pushing, including after integrating main. Use `make test-fast` where provided. Keep local tests free of container runtimes and their sockets.
- On a branch, run deep tests only for changes you make. Record the tested commit and the successful run. If those changes passed and the only later change is merging or rebasing onto a green main, reuse that result. Verify the incoming main commit is green and no new edits were introduced, run fast checks and merge without repeating deep tests just because the SHA changed.
- Treat additional edits, including manual conflict fixes that change the code, as new work. Follow the project's deep-test procedure for those changes. Never claim a reused run tested the merged SHA.
- Watch the build and required pipeline for the actual merged commit on main. If it fails, diagnose and fix it immediately, run fast checks and push the fix directly to main when permitted. Respect branch protection, never force-push, and follow the repair through a green main. Release only a commit whose required checks passed.
