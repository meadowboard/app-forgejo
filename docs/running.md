# Running the Forgejo app

The app needs PostgreSQL 16 or newer, a Forgejo access token and a public `https` address. It works with any Forgejo instance, such as a self-hosted one or [Codeberg](https://codeberg.org).

## Install

1. Start it with only `MEADOWBOARD_FORGEJO_BASE_URL` set. It serves its manifest at `<base URL>/manifest.json`.
2. In Meadowboard, an owner or admin installs the app from that URL. Meadowboard shows the app's OAuth client id and secret and its signing secret once.
3. On Forgejo, create an access token for the account the app writes as, with the `write:issue`, `read:user` and `read:repository` scopes. The last one is only for linking a pull request with an agent's tool. Then add a Forgejo webhook to each repository (or the organisation) that sends **Issues**, **Issue comment**, **Pull request**, **Push** and **Create** events to `<base URL>/hooks/forgejo` with the `application/json` content type and a secret.
4. Restart the app with all the settings below.

## Settings

| Variable | |
|---|---|
| `MEADOWBOARD_FORGEJO_BASE_URL` | The `https` URL Meadowboard reaches the app at. Required. |
| `MEADOWBOARD_FORGEJO_ADDR` | The address to listen on. Default `:8080`. |
| `MEADOWBOARD_FORGEJO_LOCALE` | The language of the text the app writes on items and issues. Default `en`. |
| `MEADOWBOARD_URL` | The workspace's URL, such as `https://acme.meadowboard.com`. |
| `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` | The app's OAuth client, from the install. Setting the id turns syncing on. |
| `MEADOWBOARD_SIGNING_SECRET` | The app's signing secret (`whsec_…`), from the install. Meadowboard signs its requests for the item panel and the tools for agents with it. |
| `DATABASE_URL` | The app's PostgreSQL database, such as `postgres://app@db/meadowboard_forgejo`. |
| `FORGEJO_URL` | The Forgejo instance, such as `https://codeberg.org`. |
| `FORGEJO_TOKEN` | A Forgejo access token that can read and write the repositories' issues and read their pull requests. |
| `FORGEJO_WEBHOOK_SECRET` | The secret of the Forgejo webhook. |
| `MEADOWBOARD_FORGEJO_ROUTES` | A JSON list of routes, for example `[{"project_id": "0193…", "repository": "acme/api", "import_issues": true, "create_issues": false}]`. |

## As a container

Every commit on `main` is published as `ghcr.io/meadowboard/app-forgejo:main` (and `:sha-<commit>` to pin one build). To build the image yourself:

The `Dockerfile` builds a small image that runs the app as an unprivileged user on port 8080. Pass the settings above as environment variables:

```sh
docker build --build-arg VERSION=1.0.0 -t meadowboard-forgejo .
docker run -p 8080:8080 -e MEADOWBOARD_FORGEJO_BASE_URL=https://forgejo-app.example.com meadowboard-forgejo
```

Put a TLS-terminating proxy in front of it for the `https` address. If the app and Meadowboard run on the same private network, list the app's host name in the server's `MB_TRUSTED_APP_HOSTS`.

