---
name: relay-webhook-security
description: Implement or audit Relay API-key authentication, signing, secret handling, outbound HTTPS transport and SSRF
  defenses, tenant-bound authorization, and security regression tests. Use before editing any outbound HTTP, auth, secret,
  or webhook signing behavior.
---

# Security-sensitive changes

Read docs/SECURITY.md and relevant API/data model. Treat endpoint URLs and all input as hostile. Identify secret exposure and trust boundaries. Never weaken controls to make local tests pass.

- Auth: high-entropy API key generated with crypto/rand, digest only, revocation and tenant scope. Ignore supplied tenant IDs; 404 cross-tenant. Never log auth header, DSN or secrets.
- Signing: HMAC-SHA256 Standard Webhooks exact raw stored body; stable event UUID and fresh attempt Unix seconds. Decode whsec_ secret before signing; standard base64 and v1 prefix. Compare test reference HMAC in constant time, verify tamper and timestamp. AES-GCM encrypt signing secret with random nonce, key ID and tenant/endpoint/version AAD.
- Outbound: HTTPS/443 only, no userinfo/fragment/zone IDs, no proxy/redirects. Parse and validate at registration but trust only dial-time resolution. Normalize mapped addresses, deny special-use ranges including transition networks and organization CIDRs; reject mixed public/private answers. Use validated IP literal in dial, keep original hostname for TLS, disable reuse. No implicit re-resolution, no insecure TLS, no production local bypass. Bound all stages and body; classify errors without leaking URL/response.
- Test with injected resolver/dialer, fake transport or isolated local TLS fixture. Assert network dial not invoked for invalid cases, no redirect secondary call, no proxy env usage. Check logs, metrics and trace attributes. Egress firewall defense is required for production; document if not tested.
- Review dependency vulnerabilities and key rotation limitations. No remote scan or external real endpoint test without explicit authorization.

Use T11–T16 and T22 in docs/TESTING.md. Release blocked for known critical/high security findings or failed SSRF tests. Document residual risks precisely.
