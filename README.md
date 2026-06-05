# moncko

An in-process MongoDB mock **you can trust**: it behaves identically to a real `mongod`, or it
fails loudly. Targeting **MongoDB 8.0.23** (8.0 LTS), verified against `mongo:8.0.23` by differential.

Every observable behaviour is exactly one of: **verified-parity** (proven against the real server),
**opted-partial** (a deliberate, documented, loud divergence — e.g. RE2 not PCRE2), or
**unimplemented** (a loud error). Silent wrong results are the one thing that must never happen.

See [`docs/design/architecture.md`](docs/design/architecture.md) for the design.

> Ground-up rebuild. The prior implementation lives in a separate POC repo and is treated only as a
> record of pitfalls, not a spec or a code source.
