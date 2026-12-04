# CLAUDE.md

Rules for Claude (and any AI assistant) working in this repo. Read this first, every session.

## Before any work

1. **Read the docs:** `docs/PROJECT_OVERVIEW.md`, `docs/ARCHITECTURE.md`, `docs/API_SPEC.md`, `docs/CODE_RULES.md`, `docs/DATA_MODEL.md` (tables of the module you touch), and the latest entries in `docs/DEVLOG.md`.
2. **Read the related code in both repos:**
   - `proptech-api` (this repo): the module you will touch and `internal/platform`.
   - `proptech-web` (sibling folder `../proptech-web`): the matching DTOs in `src/types/api.ts`, the mock handler in `src/mocks/`, and the page that calls it. The FE contract is the source of truth for request and response shapes.
3. **Work from a GitHub issue.** If there is no issue for the task, ask before starting.

## Git

- **Create a branch before writing code:** `feat/<issue-number>-<short-slug>`, `fix/…`, `chore/…`, `docs/…`. Never work on `main`.
- **Do not commit, push or open PRs.** The developer commits and opens PRs manually. When done, list the changed files and suggest a commit message (Conventional Commits, e.g. `feat(viewing): add viewing request expiry job (#12)`).

## How to build

- **Tests first:** write or update unit tests for the behaviour, see them fail, then write the code. Integration tests for repositories and endpoints.
- Follow `docs/CODE_RULES.md` (layers, folder layout, errors, validation, env config, comments).
- Every endpoint returns the standard envelope (`docs/API_SPEC.md` §1).
- Background work goes through the outbox → RabbitMQ with the JSON message envelope (`docs/ARCHITECTURE.md`). Never publish directly from a service.
- Chat text is encrypted (AES-256-GCM) before saving and never logged.
- **Third-party services are mocked** behind an adapter (`internal/integrations/<provider>/mock`). Never call a real external API.
- No hard-coded config, secrets, URLs, prices or limits: read them from env or the database.
- Keep changes inside the issue's scope. Note anything else you find in the DevLog under "Follow-ups" instead of fixing it.

## When unsure

- **Ask before deciding** anything that changes the contract, the data model, a business rule, or adds a dependency. Give 2–3 options with a recommendation.
- If the FE contract and the docs disagree, stop and ask.

## When done

1. All tests pass: `task test`, `task test:int`, `task lint`.
2. Endpoint is in `api/openapi.yaml` (shows in Swagger `/docs`) and has a Bruno request in `bruno/<module>/`.
3. Update `docs/API_SPEC.md` status for the endpoints you finished.
4. Add an entry to `docs/DEVLOG.md`.
5. Summarise: what changed, how to test it, open questions, suggested commit message.
