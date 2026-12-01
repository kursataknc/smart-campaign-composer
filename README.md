# Smart Campaign Composer

Turns a marketer's natural-language brief into an audience segment plus SMS and email copy using Claude, asks a human to approve, sends through a rate-limited queue to a mock provider, and shows live delivery status.

> Status: scaffolding. Setup, architecture and the list of what is not built will be filled in as phases land.

## Quick start (target)
```sh
cp .env.example .env     # leave ANTHROPIC_API_KEY empty to use the mock LLM
docker compose up --build
make test
```

## Docs
- [DECISIONS.md](DECISIONS.md): key decisions and reasons
- [docs/adr/](docs/adr/): full decision records
- [docs/CASE.md](docs/CASE.md): the case brief
- [ai-sessions/](ai-sessions/): scrubbed Claude session exports and an index of how AI output was verified
