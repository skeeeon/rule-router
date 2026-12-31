# Security policy

## Reporting a vulnerability

Open the [Security tab](https://github.com/skeeeon/rule-router/security) and choose
**Report a vulnerability**. The report stays private until there is a fix.
Please do not open a public issue for anything that lets a sender bypass a check or read a secret.

This is a one-maintainer project. Expect an acknowledgement within 5 working
days and a first assessment within 15. If you have heard nothing after two
weeks, write in the report again: the notification was missed.

## Supported versions

Only the newest release gets fixes. There are no maintenance branches, before
or after 1.0, so upgrade to get a fix.

## What to look at first

- **The inbound HTTP gateway** takes requests from the internet. A rule with
  `hmac` must refuse a request whose signature is missing or wrong.
- **Templates.** A value from a message must not break out of a payload, a
  subject or a URL ([Core Concepts](docs/01-core-concepts.md)).
- **Secrets.** A KV rule must not be able to read the router's environment
  ([KV Rule Store](docs/08-kv-rule-store.md)), and the auth manager must not log
  a token.

Whoever can write rules is trusted: a rule can read every KV bucket the router
lists, and send what it finds anywhere the router can reach. The `/metrics`,
`/health` and `/ready` endpoints have no login by design. Bind them to an
internal address.
