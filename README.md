# meadowboard/app-forgejo

The Forgejo app for [Meadowboard](https://meadowboard.com): it keeps Meadowboard items and Forgejo issues in sync in both directions, and links pull requests, branches and commits to the items they name.

Meadowboard is an open-source, agent-native project tracker: agents and apps work through one public API and MCP, and people supervise in a fast, accessible, local-first web client.

> **Pre-alpha.** Work in progress. Not for production.

## How it works

The app is an ordinary Meadowboard app. It uses only the public API through the [Go SDK](https://github.com/meadowboard/sdk-go) and its two-way sync helper, `extsync`, and has no privileges beyond the scopes an admin grants it at install time.

Each route connects a Meadowboard project with a Forgejo repository:

- **Meadowboard to Forgejo.** Changes to a linked item's title, description and status are written to its issue right away. Done and cancelled items close the issue. Forgejo has no "not planned" close reason, so the app remembers which issues it closed for a cancelled item; an issue someone reopens or closes again on Forgejo counts as done. New comments are copied to the issue. With `create_issues`, every new item of the project gets an issue too. Leave it off for a public repository unless everything in the project may be published.
- **Forgejo to Meadowboard.** Edits to a linked issue's title, description and open or closed state come back as proposals, so a person reviews them before they apply. With `import_issues`, every new open issue becomes a proposed new item. Comments on linked issues are copied to the item.
- **Both sides changed the same thing?** The newer change wins. A rejected proposal keeps Meadowboard's version, and the app writes it back to the issue.
- Each linked item shows its issue in the app's own custom fields. The app keeps its own state (which item is linked to which issue) in its own PostgreSQL database, and never echoes its own changes back.
- **Pull requests, branches and commits** that name an item by its reference, such as `MDW-12` in a branch name, a commit message or a pull request title, show up in the app's panel on the item. When a pull request that says it closes an item ("Fixes MDW-12", "closes", "resolves") is merged, the app proposes moving the item to done, with the pull request as evidence.
- Forgejo reports changes by webhook. If deliveries are missed, for example while the app is down, the app catches up by asking Forgejo for recently updated issues every 10 minutes.

Confidential items are never synced: the app doesn't ask for `confidential:read`, so it can't see them.

## Run it

The app needs PostgreSQL 16 or newer, a Forgejo access token and a public `https` address. It works with any Forgejo instance, such as a self-hosted one or [Codeberg](https://codeberg.org).

1. Start it with only `MEADOWBOARD_FORGEJO_BASE_URL` set. It serves its manifest at `<base URL>/manifest.json`.
2. In Meadowboard, an owner or admin installs the app from that URL. Meadowboard shows the app's OAuth client id and secret and its signing secret once.
3. On Forgejo, create an access token for the account the app writes as, with the `write:issue` and `read:user` scopes. Then add a Forgejo webhook to each repository (or the organisation) that sends **Issues**, **Issue comment**, **Pull request**, **Push** and **Create** events to `<base URL>/hooks/forgejo` with the `application/json` content type and a secret.
4. Restart the app with all the settings below.

| Variable | |
|---|---|
| `MEADOWBOARD_FORGEJO_BASE_URL` | The `https` URL Meadowboard reaches the app at. Required. |
| `MEADOWBOARD_FORGEJO_ADDR` | The address to listen on. Default `:8080`. |
| `MEADOWBOARD_FORGEJO_LOCALE` | The language of the text the app writes on items and issues. Default `en`. |
| `MEADOWBOARD_URL` | The workspace's URL, such as `https://acme.meadowboard.com`. |
| `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` | The app's OAuth client, from the install. Setting the id turns syncing on. |
| `MEADOWBOARD_SIGNING_SECRET` | The app's signing secret (`whsec_…`), from the install. Meadowboard signs its requests for the item panel with it. |
| `DATABASE_URL` | The app's PostgreSQL database, such as `postgres://app@db/meadowboard_forgejo`. |
| `FORGEJO_URL` | The Forgejo instance, such as `https://codeberg.org`. |
| `FORGEJO_TOKEN` | A Forgejo access token that can read and write the repositories' issues. |
| `FORGEJO_WEBHOOK_SECRET` | The secret of the Forgejo webhook. |
| `MEADOWBOARD_FORGEJO_ROUTES` | A JSON list of routes, for example `[{"project_id": "0193…", "repository": "acme/api", "import_issues": true, "create_issues": false}]`. |

### As a container

The `Dockerfile` builds a small image that runs the app as an unprivileged user on port 8080. Pass the settings above as environment variables:

```sh
docker build --build-arg VERSION=1.0.0 -t meadowboard-forgejo .
docker run -p 8080:8080 -e MEADOWBOARD_FORGEJO_BASE_URL=https://forgejo-app.example.com meadowboard-forgejo
```

Put a TLS-terminating proxy in front of it for the `https` address. If the app and Meadowboard run on the same private network, list the app's host name in the server's `MB_TRUSTED_APP_HOSTS`.

## Develop

```sh
go test -short ./...   # unit tests
go test ./...          # and the store's tests against PostgreSQL (needs Docker)
./scripts/e2e.sh       # end-to-end tests against a real server (needs Docker)
golangci-lint run
```

The end-to-end tests in `e2e/` build the server at the commit pinned in `e2e/SERVER_VERSION`, start it with PostgreSQL and a test mail server, sign in as the workspace owner, and install the app from its manifest. A fake Forgejo API stands in for a Forgejo instance, and the tests send it signed webhooks. They check, through Meadowboard's public API, that items become issues and their changes and comments reach Forgejo, that edits and new issues on Forgejo come back as proposals (and a rejected one is undone on the issue), that comments are copied once, that pull requests show in the side panel and a merged one proposes closing the item, that a cancelled item's issue is closed without the app proposing anything back, that a reopened issue proposes reopening its item, and that a confidential item never reaches Forgejo.

Set `MB_TEST_PG_IMAGE` (for example `postgres:16`) to test the store against another PostgreSQL version.

Read [`AGENTS.md`](AGENTS.md) and [`CONTRIBUTING.md`](CONTRIBUTING.md) first.

## Translations

[![Translation status](https://hosted.weblate.org/widget/meadowboard/app-forgejo/svg-badge.svg)](https://hosted.weblate.org/projects/meadowboard/app-forgejo/)

Translations are managed on [Hosted Weblate](https://hosted.weblate.org/engage/meadowboard/). English (`locales/en.json`) is the source language. Czech and German are translated in Weblate only, and Weblate sends the changes back as pull requests. To help translate, sign up on Weblate and pick a language. Please don't edit the translated catalogues here by hand.

## License

Apache License 2.0.
