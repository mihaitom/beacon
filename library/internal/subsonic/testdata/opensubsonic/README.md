# OpenSubsonic response schemas

Copied from [opensubsonic/open-subsonic-api](https://github.com/opensubsonic/open-subsonic-api),
folder `openapi/`, commit `c980eb6` (2026-12-11): `schemas/`, `responses/`,
the endpoint descriptions `endpoints/*.json` and the response folders under
`endpoints/`. Apache License 2.0, see `LICENSE`.
Unchanged.

`schema_test.go` validates every JSON answer the suite receives against the
answer schema of its endpoint, found through `endpoints/<method>.json`.
To update, copy the same folders from a newer commit and note it here.
