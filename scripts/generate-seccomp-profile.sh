#!/usr/bin/env bash
# Regenerate apps/emulator/seccomp/nimbus.json from the upstream moby default
# seccomp profile. The Nimbus profile moves the namespace-sandbox syscalls
# (clone, clone3, unshare, mount, umount2, pivot_root, setns) out of the
# CAP_SYS_ADMIN gate so the bubblewrap marketplace validation sandbox can run
# as the unprivileged nimbus user; capability checks still apply outside the
# sandbox-created user namespace. Requires curl and jq.
set -euo pipefail

moby_ref=${1:-v28.3.3}
root=$(cd "$(dirname "$0")/.." && pwd)
out="${root}/seccomp/nimbus.json"

tmp=$(mktemp)
trap 'rm -f "${tmp}"' EXIT
curl -fsSL "https://raw.githubusercontent.com/moby/moby/${moby_ref}/profiles/seccomp/default.json" -o "${tmp}"

jq '
  .syscalls = [
    {names: ["clone", "clone3", "unshare", "mount", "umount2", "pivot_root", "setns"], action: "SCMP_ACT_ALLOW"},
    (.syscalls[] | .names -= ["clone", "clone3", "unshare", "mount", "umount2", "pivot_root", "setns"] | select(.names | length > 0))
  ] |
  . + {comment: "Nimbus emulator seccomp profile: the moby/Docker default profile plus the namespace-sandbox syscalls (clone, clone3, unshare, mount, umount2, pivot_root, setns) moved out of the CAP_SYS_ADMIN gate so the bubblewrap marketplace validation sandbox can create user/mount/PID namespaces as the unprivileged nimbus user. Capability checks still apply outside the sandbox-created user namespace. Regenerate with apps/emulator/scripts/generate-seccomp-profile.sh."}
' "${tmp}" > "${out}"

echo "wrote ${out} from moby ${moby_ref}"
