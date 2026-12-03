# Keep hosting behind a Host Provider adapter

Hosted Orca is provider-independent even though v1 supports only Fly.io. Each Installation selects one Host Provider responsible for one Orca Host, and the reference deployment colocates that Host and its scale-to-zero Lifecycle Controller on Fly to keep setup and cost contained.

## Consequences

The core lifecycle vocabulary is create, status, wake, stop, and replace rather than provider-specific APIs. Supporting only Fly initially is deliberate scope, not a reason to specialize the adapter contract to Fly. Automatic pause/resume, additional providers, and cross-provider migration are deferred rather than hidden behind untested abstractions.
