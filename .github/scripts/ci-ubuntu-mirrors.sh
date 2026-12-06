#!/usr/bin/env bash
# Select a reachable HTTPS Ubuntu mirror before apt runs. Keep Ubuntu's signed
# Release/package verification and bound failures in disposable CI only.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == "true" ]] || { echo "CI-only helper" >&2; exit 1; }
ci_apt_dir=${SUB2API_CI_APT_DIR:-/etc/apt}
ci_codename=${SUB2API_CI_UBUNTU_CODENAME:-$(. /etc/os-release; printf '%s' "$VERSION_CODENAME")}
[[ "$ci_codename" =~ ^[a-z]+$ ]] || { echo "Invalid Ubuntu codename" >&2; exit 1; }
ci_mirror=''
for candidate in https://mirrors.mit.edu/ubuntu https://azure.archive.ubuntu.com/ubuntu https://archive.ubuntu.com/ubuntu; do
  reachable=true
  for suite in "$ci_codename" "$ci_codename-updates" "$ci_codename-security"; do
    if ! curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
      --connect-timeout 5 --max-time 10 --output /dev/null "$candidate/dists/$suite/InRelease"; then
      reachable=false
      break
    fi
  done
  if [[ "$reachable" == true ]]; then ci_mirror=$candidate; break; fi
done
[[ -n "$ci_mirror" ]] || { echo "No reachable signed Ubuntu mirror; refusing to change apt sources" >&2; exit 1; }
echo "CI Ubuntu mirror: $ci_mirror"
# Replace the mirror transport itself, not only its candidate list. Otherwise
# apt can keep resolving individual packages through a failing mirror route.
sudo python3 - "$ci_apt_dir" "$ci_mirror" <<'PY'
from pathlib import Path
import sys
root, mirror = Path(sys.argv[1]), sys.argv[2]
paths = [root / 'sources.list', *sorted((root / 'sources.list.d').glob('*.list')), *sorted((root / 'sources.list.d').glob('*.sources'))]
for path in paths:
    if not path.is_file():
        continue
    original = path.read_text()
    updated = original
    for name in ('apt-mirrors.txt', 'apt-security-mirrors.txt'):
        updated = updated.replace('mirror+file:/etc/apt/' + name, mirror)
    if updated != original:
        path.write_text(updated)
for name in ('apt-mirrors.txt', 'apt-security-mirrors.txt'):
    path = root / name
    if path.is_file():
        path.write_text(mirror + '\n')
(root / 'apt.conf.d').mkdir(exist_ok=True)
(root / 'apt.conf.d' / '99-sub2api-ci-timeouts').write_text(
    'Acquire::http::Timeout "30";\nAcquire::https::Timeout "30";\nAcquire::Retries "2";\n')
PY
