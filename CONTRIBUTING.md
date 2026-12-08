# Contributing

Read the [implementation backlog](docs/IMPLEMENTATION_BACKLOG.md) and [threat model](docs/security/THREAT_MODEL.md) before changing code. Submit one bounded backlog item per change, update tests and docs, report the checks you ran, and identify Unraid compatibility assumptions. Maintain read-only behavior and strict source evidence. Use synthetic test fixtures and keep API keys, private inventories, backup archives, and environment values local. Production packaging requires an independent security review.

## WebGUI translations

Put complete display sentences in `t()` and use named placeholders for variable values. Use `p()` for count-dependent sentences. Keep source identifiers and machine fields outside translation. The locale registry follows [Unraid’s WebGUI language list](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/languages.key) and includes codes from [Unraid’s official language-pack repositories](https://github.com/orgs/unraid/repositories?q=lang-).

Edit locale JSON in `internal/server/static/locales/`. Run `node scripts/localize.mjs --check` to validate source coverage, placeholders, product names, and plural forms. The optional maintainer command `node scripts/localize.mjs --translate` submits fixed English interface messages for translation and fills missing entries. Review generated phrasing in context. Installed clients read packaged catalogs locally.

The project is distributed under the [MIT License](LICENSE). Third-party materials retain their own licenses.
