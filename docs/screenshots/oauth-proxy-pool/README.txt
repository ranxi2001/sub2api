Historical UI evidence for PR #1213

Actual ProxiesView and OAuthInitialProxyPool; synthetic API, layout shell stubbed.
Before component: 62178eeb374d8d6c62c48bdbb1987eb11a5c99fe (v2.27.3).
Captured source: cf208c1ba23ec181279ad8e6ed6539c0be60254e.
Remote CI provenance: https://github.com/ranxi2001/sub2api/actions/runs/47664572508
Artifact: oauth-static-proxy-ui-47664572508 (ID 15994091075), originally containing
oauth-pool-management/{before-autoconfig.png,after-autoconfig.png,ip-management-oauth-pool.png,ip-management-mobile-dark.png}.
GitHub reported this artifact unexpired on 2026-12-07, expiring 2026-12-20.
Historical committed copies: https://github.com/ranxi2001/sub2api/tree/6897eb41e9deb7ca7cf765413c692fc994207d0f/docs/screenshots/oauth-proxy-pool

The four comparison PNGs were removed from the current source tree in accordance
with CONTRIBUTING.md. Their original bytes and source/checksum manifest are
preserved in the maintenance handoff's screenshot-originals directory. The parent
maintainer owns uploading these actual assets as PR attachments and replacing the
PR body links; no attachment URL has been published by this repair.

The historical fixture recorded adding 212 filtered proxies from a fixed catalog,
retaining an existing member and priority. It did not test production navigation,
upstream inference, concurrent pagination, or the subsequent cleanup repair.
Filtered bulk operations still use offset pagination: equal totals and unique ID
counts do not establish a consistent snapshot. Concurrent edits may omit matches;
refresh and repeat the operation if needed. Cleanup now verifies members by ID and
removes only normalized HTTP 404 results, using the latest configuration revision.
The new component regressions and updated English/Chinese hint await remote CI;
no screenshots or runtime checks were generated locally for this repair.
