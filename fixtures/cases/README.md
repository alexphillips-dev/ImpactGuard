# Fixture case catalog

These are synthetic, safe, hand-authored datasets. The main graph example is `../homelab.json`.

- `shared-network.json` demonstrates **two containers attached to the same network without a service-to-service dependency**.
- `ambiguous-share.json` demonstrates a container whose appdata uses an Unraid `/mnt/user` share. It must not be assigned to a physical pool without authoritative share/backing evidence.
- `cyclic-services.json` demonstrates a cycle; reverse analysis must terminate.
- `expected-cases.json` records expected counts for automated fixture regression tests.

Source metadata and risk labels are illustrative. Do not use these as actual host readiness evidence.
