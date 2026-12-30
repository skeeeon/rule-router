# NATS Auth Manager

Standalone application that manages authentication tokens for external APIs and stores them in NATS KV buckets. Enables rule-router (all features) to access tokens via `@kv.*` template syntax without any code changes.

## Features

- **OAuth2 Client Credentials**: Automatic token acquisition and refresh for OAuth2 APIs
- **Custom HTTP Authentication**: Support for proprietary authentication endpoints
- **Automatic Token Refresh**: Time-based or expiry-based refresh strategies
- **NATS KV Storage**: Tokens stored in NATS Key-Value buckets for fast access
- **Environment Variable Support**: Secure credential management via `${VAR}` syntax
- **Zero-Impact Integration**: Existing apps use tokens via `@kv.tokens.*` references

## Quick Start

### 1. Create KV Bucket

```bash
nats kv add tokens
```

On an account that requires a maximum size, such as Synadia Cloud, add `--max-bucket-size`.

### 2. Set Environment Variables

```bash
export OAUTH_CLIENT_ID="my-client"
export OAUTH_CLIENT_SECRET="my-secret"
```

### 3. Configure Provider

Create `config/auth-manager.yaml`:

```yaml
nats:
  urls: ["nats://localhost:4222"]
  credsFile: "/etc/nats/rule-router.creds"

storage:
  bucket: "tokens"

logging:
  level: info
  encoding: json

providers:
  - id: "example-api"
    type: oauth2
    tokenUrl: "https://auth.example.com/oauth/token"
    clientId: "${OAUTH_CLIENT_ID}"
    clientSecret: "${OAUTH_CLIENT_SECRET}"
    scopes: ["read", "write"]
    refreshBefore: "5m"
    kvKey: "example-api"
```

### 4. Run

```bash
./nats-auth-manager --config config/auth-manager.yaml
```

### 5. Use Tokens in Rules

List the bucket in `rule-router`'s own config, or the lookup finds nothing:

```yaml
kv:
  enabled: true
  buckets:
    - "tokens"
```

```yaml
# In a gateway rule (NATS trigger, HTTP action)
action:
  http:
    url: "https://api.example.com/v1/orders"
    method: POST
    passthrough: true
    headers:
      Authorization: "Bearer {@kv.tokens.example-api}"
```

## Provider Types

### OAuth2 Client Credentials

Authenticates using OAuth2 client credentials grant. Automatically calculates refresh interval based on token expiry.

```yaml
providers:
  - id: "my-api"
    type: oauth2
    tokenUrl: "https://api.example.com/oauth/token"
    clientId: "${CLIENT_ID}"
    clientSecret: "${CLIENT_SECRET}"
    scopes: ["read", "write"]
    refreshBefore: "5m"  # Refresh 5 minutes before expiry
    kvKey: "my-api"
```

**Fields:**
- `tokenUrl` (required): OAuth2 token endpoint
- `clientId` (required): OAuth2 client ID
- `clientSecret` (required): OAuth2 client secret
- `scopes` (optional): OAuth2 scopes
- `refreshBefore` (required): Duration before expiry to refresh (e.g., "5m", "1h")
- `kvKey` (optional): KV bucket key (defaults to provider ID)

### Custom HTTP Authentication

For proprietary authentication endpoints. Uses time-based refresh.

```yaml
providers:
  - id: "pocketbase"
    type: custom-http
    authUrl: "https://pb.example.com/api/collections/users/auth-with-password"
    method: POST
    headers:
      Content-Type: "application/json"
    body: |
      {
        "identity": "${PB_EMAIL}",
        "password": "${PB_PASSWORD}"
      }
    tokenPath: "token"
    refreshEvery: "30m"
    kvKey: "pocketbase"
```

**Fields:**
- `authUrl` (required): Authentication endpoint URL
- `method` (optional): HTTP method (defaults to POST)
- `headers` (optional): HTTP headers
- `body` (optional): Request body with `${VAR}` variable substitution
- `tokenPath` (required): JSON path to extract token (e.g., "token", "data.access_token")
- `refreshEvery` (required): Fixed refresh interval (e.g., "30m", "1h")
- `kvKey` (optional): KV bucket key (defaults to provider ID)

## Environment Variables

Use `${VAR_NAME}` syntax in configuration for secure credential management:

```yaml
clientId: "${OAUTH_CLIENT_ID}"
clientSecret: "${OAUTH_CLIENT_SECRET}"
body: |
  {
    "username": "${API_USER}",
    "password": "${API_PASS}"
  }
```

**Important**: If a referenced environment variable is not set, the application refuses to start and lists the missing variables. Set them, or remove the `${}` references from the config.

## Configuration Reference

### NATS Section

```yaml
nats:
  urls: ["nats://localhost:4222"]
  
  # Choose one authentication method:
  credsFile: "/etc/nats/rule-router.creds"
  # username: "auth-manager"
  # password: "secret"
  # token: "mytoken"
  # nkeySeedFile: "/path/to/nkey.seed"
  
  # Optional TLS
  tls:
    enable: true
    certFile: "/etc/ssl/nats/client-cert.pem"
    keyFile: "/etc/ssl/nats/client-key.pem"
    caFile: "/etc/ssl/nats/ca.pem"
    insecure: false
```

### Storage Section

```yaml
storage:
  bucket: "tokens"      # KV bucket name (default "tokens"); must already exist
```

### Logging Section

```yaml
logging:
  level: info           # debug | info | warn | error
  encoding: json        # json | console
  outputPath: stdout    # stdout | stderr | file path (default stdout)
```

### Metrics Section

```yaml
metrics:
  enabled: true         # default false
  address: ":2113"      # default ":2113"
```

### Environment Overrides

Keys that appear in the config file can be overridden with `AUTH_MGR_`-prefixed environment variables, `.` replaced by `_` (e.g. `AUTH_MGR_STORAGE_BUCKET=tokens-dev`). The `RR_` variables read by `rule-router` have no effect here.

### Command-Line Flags

- `--config` — config file path (default `config/auth-manager.yaml`)
- `--version` — print the version and exit

### Startup

The manager waits for as long as no NATS server can be reached, trying again at most 15 seconds apart. It fetches no tokens until it is connected. Rejected credentials and TLS errors end startup with an error after 10 attempts, and a missing KV bucket ends it at once.

## Token Access Patterns

Tokens are stored in NATS KV using the `kvKey` from provider configuration. The value is the bare token string (the OAuth2 access token, or the value at `tokenPath`), not a JSON document. Access them in rules using:

```yaml
headers:
  Authorization: "Bearer {@kv.tokens.example-api}"
```

## Monitoring

### Logs

Structured JSON logs include:
- Authentication success/failure events
- Token refresh schedules
- Provider configuration details
- Error messages with context

### Metrics

Prometheus metrics available at `:2113/metrics` (if enabled), all labeled by `provider` (which carries the provider's `kvKey`):
- `authmgr_auth_success_total` — successful authentications
- `authmgr_auth_failures_total` — failed authentications
- `authmgr_auth_duration_seconds` — authentication request duration
- `authmgr_kv_store_failures_total` — tokens obtained but not written to KV

The metrics server serves `/metrics` only; there are no `/health` or `/ready` endpoints on this binary.

### Service Discovery

Each instance registers on the NATS micro discovery protocol (`$SRV`) as `nats-auth-manager`, once its refresh loops are running:

```bash
nats micro ls
nats micro info nats-auth-manager
```

It is identity only, with no endpoints: the version (an unstamped build reports `0.0.0-dev`), start time, and metadata `host`, `bucket`, and `kvKeys` (the comma-separated keys this instance keeps fresh). Use it to confirm the manager is up, and to catch **duplicate instances**: two managers on one bucket both refresh every token, and a provider that revokes the previous token on issue makes them invalidate each other.

The credential needs to subscribe to `$SRV.>` and publish replies to the requester's inbox (`_INBOX.>`, or `allow_responses`). Discovery is never fatal: without the permission the manager runs normally and is not listed, and the server's refusals are logged as `NATS asynchronous error` lines.

## Troubleshooting

### Token Not Found

**Problem**: Rules report `@kv.tokens.my-api` not found

**Solutions**:
1. Check auth-manager logs for authentication failures
2. Verify KV bucket exists: `nats kv ls`
3. Check token is stored: `nats kv get tokens my-api`
4. Verify provider `kvKey` matches rule reference

### Authentication Failures

**Problem**: Provider authentication failing

**Solutions**:
1. Verify environment variables are set: `echo $CLIENT_ID`
2. Check credentials are correct
3. Test authentication manually using curl
4. Review auth-manager debug logs: `level: debug`

### Token Refresh Issues

**Problem**: Tokens not refreshing

**Solutions**:
1. Check refresh interval configuration
2. Verify auth-manager is running
3. Look for errors in logs
4. Ensure NATS connection is stable

## Best Practices

1. **Use .creds Files**: Preferred NATS authentication method for production
2. **Environment Variables**: Never hardcode secrets in config files
3. **Separate KV Buckets**: Consider separate buckets for dev/staging/prod
4. **Monitor Logs**: Set up alerts for authentication failures
5. **Test Manually**: Use `nats kv get tokens <key>` to verify tokens
6. **Refresh Buffer**: Set `refreshBefore` to at least 5 minutes for OAuth2
7. **Single Instance**: Only run one auth-manager instance per environment

## Examples

### Example 1: OAuth2 API

```bash
export OAUTH_CLIENT_ID="my-client"
export OAUTH_CLIENT_SECRET="my-secret"
```

```yaml
# config/auth-manager.yaml
providers:
  - id: "example-api"
    type: oauth2
    tokenUrl: "https://auth.example.com/oauth/token"
    clientId: "${OAUTH_CLIENT_ID}"
    clientSecret: "${OAUTH_CLIENT_SECRET}"
    scopes: ["read", "write"]
    refreshBefore: "5m"
    kvKey: "example-api"
```

```yaml
# In a gateway rule
action:
  http:
    url: "https://api.example.com/v1/orders"
    method: POST
    passthrough: true
    headers:
      Authorization: "Bearer {@kv.tokens.example-api}"
```

### Example 2: PocketBase

```bash
export PB_EMAIL="service@example.com"
export PB_PASSWORD="secretpassword"
```

```yaml
# config/auth-manager.yaml
providers:
  - id: "pocketbase"
    type: custom-http
    authUrl: "https://pb.example.com/api/collections/users/auth-with-password"
    method: POST
    headers:
      Content-Type: "application/json"
    body: |
      {
        "identity": "${PB_EMAIL}",
        "password": "${PB_PASSWORD}"
      }
    tokenPath: "token"
    refreshEvery: "30m"
    kvKey: "pocketbase"
```

```yaml
# In a gateway rule. PocketBase takes the bare token, without "Bearer".
action:
  http:
    url: "https://pb.example.com/api/collections/events/records"
    method: POST
    passthrough: true
    headers:
      Authorization: "{@kv.tokens.pocketbase}"
```

## Security Considerations

1. **Credential Storage**: Use environment variables or secret management systems
2. **NATS Authentication**: Always use .creds files or NKeys in production
3. **TLS**: Enable TLS for NATS connections in production
4. **Token Visibility**: Tokens in KV buckets are visible to all NATS clients with access
5. **Least Privilege**: Grant only necessary OAuth2 scopes
6. **Audit Logs**: Monitor authentication events and token access patterns
