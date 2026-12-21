#!/usr/bin/env bash
# release-ko.sh
#
# End-to-end build, backup, playbook sync, image transfer, canary deployment,
# verification, and rollback helper for self-hosted KubeOperator (pass --host or TARGET_HOST).
#
# Design principles:
# - Never mutates upstream /opt/kubeoperator/docker-compose.yml or kubeoperator.conf;
#   uses /opt/kubeoperator/docker-compose.override.yml so ONLY `server` and `ui`
#   switch to the new tag while `kobe`, `kotf`, `mysql`, `nexus`, `kubepi` stay intact.
# - Automatically restarts `nginx` after recreating `server`/`ui` so nginx does not
#   cache stale container IPs.
# - Stores timestamped backups of MySQL `ko`, kobe playbooks, and compose files under
#   /opt/kubeoperator_release_backup/<release-id> for one-command rollback.
# - Zero hardcoded credentials.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
KO_REPO="${KO_REPO:-$(cd "${SCRIPT_DIR}/.." && pwd)}"
ANSIBLE_REPO="${ANSIBLE_REPO:-$(cd "${KO_REPO}/../ansible" && pwd)}"
NEEKO_REPO="${NEEKO_REPO:-$(cd "${KO_REPO}/../neeko" && pwd)}"

TARGET_HOST="${TARGET_HOST:-}"
SSH_USER="${SSH_USER:-root}"
KO_REMOTE_DIR="${KO_REMOTE_DIR:-/opt/kubeoperator}"
BACKUP_BASE="${BACKUP_BASE:-/opt/kubeoperator_release_backup}"

IMAGE_PREFIX="${IMAGE_PREFIX:-kubeoperator-local}"
RELEASE_TAG="${RELEASE_TAG:-v3.16.4-rolling.1}"
ARCH="${ARCH:-amd64}"
GOPROXY_VAL="${GOPROXY_VAL:-https://goproxy.cn,direct}"
NPM_REGISTRY="${NPM_REGISTRY:-https://registry.npmmirror.com}"
LEGACY_ASSETS_IMAGE="${LEGACY_ASSETS_IMAGE:-registry.cn-qingdao.aliyuncs.com/kubeoperator/server:v3.16.4-amd64}"
PRESERVE_ROLE_PATHS="${PRESERVE_ROLE_PATHS:-}"
ROLLBACK_BACKUP_ID=""
DRY_RUN=false

SERVER_IMAGE=""
UI_IMAGE=""

log()  { printf '[%s] [INFO] %s\n'  "$(date '+%H:%M:%S')" "$*"; }
warn() { printf '[%s] [WARN] %s\n'  "$(date '+%H:%M:%S')" "$*" >&2; }
die()  { printf '[%s] [ERROR] %s\n' "$(date '+%H:%M:%S')" "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage: release-ko.sh <command> [options]

Commands:
  build             Build local server & neeko Docker images and verify image contents
  backup            Snapshot MySQL `ko`, kobe playbooks, and compose config on target host
  sync-playbooks    Rsync local ansible/ into /opt/kubeoperator/data/kobe/project/ko and syntax-check inside kobe
  push-images       Stream built server & neeko images to target host over SSH (`docker save | ssh docker load`)
  deploy            Write docker-compose.override.yml for server & ui, recreate containers, reload nginx, and verify
  verify            Run non-destructive health, DB migration, security (/proxy 401), and preflight checks
  rollback          Remove docker-compose.override.yml, restore server & ui to v3.16.4, and optionally restore playbooks
  all               Run: build -> backup -> sync-playbooks -> push-images -> deploy

Options:
  --host <ip>               Target host (or set $TARGET_HOST; required for remote actions)
  --user <user>             SSH user (default: root)
  --tag <tag>               Release tag without arch suffix (default: v3.16.4-rolling.1)
  --arch <arch>             Target arch (default: amd64)
  --image-prefix <prefix>        Image repo prefix (default: kubeoperator-local)
  --preserve-role-path <path>    Relative path under roles/ to preserve on remote during sync-playbooks (repeatable)
  --backup-id <id>               Backup directory timestamp under /opt/kubeoperator_release_backup (for rollback)
  --dry-run                 Print commands without executing mutating actions
  -h, --help                Show this help
EOF
}

CMD="${1:-}"
if [[ -z "$CMD" || "$CMD" == "-h" || "$CMD" == "--help" ]]; then
  usage
  exit 0
fi
shift

while [[ $# -gt 0 ]]; do
  case "$1" in
    --host)          TARGET_HOST="$2"; shift 2 ;;
    --user)          SSH_USER="$2"; shift 2 ;;
    --tag)           RELEASE_TAG="$2"; shift 2 ;;
    --arch)          ARCH="$2"; shift 2 ;;
    --image-prefix)  IMAGE_PREFIX="$2"; shift 2 ;;
    --preserve-role-path)
      if [[ -n "$PRESERVE_ROLE_PATHS" ]]; then
        PRESERVE_ROLE_PATHS="${PRESERVE_ROLE_PATHS},$2"
      else
        PRESERVE_ROLE_PATHS="$2"
      fi
      shift 2
      ;;
    --backup-id)     ROLLBACK_BACKUP_ID="$2"; shift 2 ;;
    --dry-run)       DRY_RUN=true; shift ;;
    -h|--help)       usage; exit 0 ;;
    *)               die "Unknown option: $1" ;;
  esac
done

SERVER_IMAGE="${IMAGE_PREFIX}/server:${RELEASE_TAG}-${ARCH}"
UI_IMAGE="${IMAGE_PREFIX}/neeko:${RELEASE_TAG}-${ARCH}"
SSH_TARGET="${SSH_USER}@${TARGET_HOST}"

require_target_host() {
  [[ -n "$TARGET_HOST" ]] || die "Target host is required: pass --host <ip> or set TARGET_HOST"
}

ssh_bash() {
  require_target_host
  # Remote host root shell may be fish; always execute via `bash -s`.
  ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_TARGET" 'bash -s'
}

cmd_build() {
  [[ -f "${KO_REPO}/Dockerfile" ]] || die "KubeOperator Dockerfile not found at ${KO_REPO}"
  [[ -f "${NEEKO_REPO}/Dockerfile" ]] || die "neeko Dockerfile not found at ${NEEKO_REPO}"

  local build_net_args=()
  if ! docker network inspect bridge >/dev/null 2>&1; then
    build_net_args+=(--network=host)
  fi
  local proxy_args=()
  for v in http_proxy https_proxy HTTP_PROXY HTTPS_PROXY no_proxy NO_PROXY; do
    if [[ -n "${!v:-}" ]]; then
      proxy_args+=(--build-arg "${v}=${!v}")
    fi
  done

  log "Building server image: ${SERVER_IMAGE}"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] docker build ${build_net_args[*]} --platform linux/${ARCH} --build-arg GOPROXY=${GOPROXY_VAL} --build-arg GOARCH=${ARCH} --build-arg LEGACY_ASSETS_IMAGE=${LEGACY_ASSETS_IMAGE} -t ${SERVER_IMAGE} ${KO_REPO}"
    log "[DRY-RUN] docker build ${build_net_args[*]} --platform linux/${ARCH} --build-arg NPM_REGISTRY=${NPM_REGISTRY} -t ${UI_IMAGE} ${NEEKO_REPO}"
    return 0
  fi

  docker build "${build_net_args[@]}" "${proxy_args[@]}" --platform "linux/${ARCH}" \
    --build-arg "GOPROXY=${GOPROXY_VAL}" \
    --build-arg "GOARCH=${ARCH}" \
    --build-arg "LEGACY_ASSETS_IMAGE=${LEGACY_ASSETS_IMAGE}" \
    -t "${SERVER_IMAGE}" \
    "${KO_REPO}"

  log "Verifying server image contents (${SERVER_IMAGE})"
  docker run --rm --network=none --entrypoint /bin/bash "${SERVER_IMAGE}" -c '
    set -euo pipefail
    test -x /usr/local/bin/ko-server
    test -x /usr/local/bin/kubectl
    test -x /usr/local/bin/velero
    test -f /usr/local/lib/ko/migration/140_add_manifests_121_to_128.up.sql
    test -f /usr/local/lib/ko/migration/141_add_manifests_129_to_138.up.sql
    test -f /checks/deploymentMissingReplicas.yaml
    kubectl version --client
  '

  log "Building neeko UI image: ${UI_IMAGE}"
  docker build "${build_net_args[@]}" "${proxy_args[@]}" --platform "linux/${ARCH}" \
    --build-arg "NPM_REGISTRY=${NPM_REGISTRY}" \
    -t "${UI_IMAGE}" \
    "${NEEKO_REPO}"

  log "Verifying neeko image contents (${UI_IMAGE})"
  docker run --rm --network=none --entrypoint /bin/sh "${UI_IMAGE}" -c '
    set -eu
    test -f /opt/neeko/index.html
    test -f /etc/nginx/conf.d/default.conf
  '
  log "Build & image verification succeeded."
}

cmd_backup() {
  require_target_host
  local ts
  ts="$(date '+%Y%m%d-%H%M%S')"
  local bdir="${BACKUP_BASE}/${ts}"
  log "Creating pre-release backup on ${SSH_TARGET}:${bdir}"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] Backup MySQL ko, kobe playbooks, and compose files into ${bdir}"
    return 0
  fi

  ssh_bash <<EOF
set -euo pipefail
mkdir -p "${bdir}"
echo "[remote] Dumping MySQL database ko..."
docker exec kubeoperator_mysql sh -c 'exec mysqldump -uroot -p"\$MYSQL_ROOT_PASSWORD" --single-transaction --routines --triggers ko' | gzip > "${bdir}/ko.sql.gz"
test -s "${bdir}/ko.sql.gz"

echo "[remote] Archiving kobe playbooks..."
tar -czf "${bdir}/kobe-ko.tar.gz" -C "${KO_REMOTE_DIR}/data/kobe/project" ko
test -s "${bdir}/kobe-ko.tar.gz"

echo "[remote] Backing up compose & conf..."
cp -a "${KO_REMOTE_DIR}/docker-compose.yml" "${KO_REMOTE_DIR}/kubeoperator.conf" "${bdir}/"
if [ -f "${KO_REMOTE_DIR}/docker-compose.override.yml" ]; then
  cp -a "${KO_REMOTE_DIR}/docker-compose.override.yml" "${bdir}/"
fi
ls -lh "${bdir}"
echo "BACKUP_ID=${ts}"
EOF
}

cmd_sync_playbooks() {
  require_target_host
  [[ -f "${ANSIBLE_REPO}/92-upgrade-rolling-node.yml" ]] || die "Ansible repo missing rolling playbooks at ${ANSIBLE_REPO}"
  local remote_ko="${KO_REMOTE_DIR}/data/kobe/project/ko"

  # IMPORTANT: /opt/kubeoperator/data/kobe/project/ko ALSO contains per-cluster runtime
  # directories (e.g. <cluster-name>/kubeconfig/config). NEVER use --delete at top-level ko/!
  local rsync_flags=(-avc --exclude='.git' --exclude='.gitignore' --exclude='._*')
  if [[ "$DRY_RUN" == "true" ]]; then
    rsync_flags+=(-n)
  fi

  local role_rsync_flags=("${rsync_flags[@]}" --delete)
  if [[ -n "$PRESERVE_ROLE_PATHS" ]]; then
    IFS=',' read -ra _preserve_list <<< "$PRESERVE_ROLE_PATHS"
    for p in "${_preserve_list[@]}"; do
      p="${p#/}"
      [[ -n "$p" ]] && role_rsync_flags+=(--exclude="/${p}")
    done
  fi

  log "Syncing playbooks (*.yml) and roles/ -> ${SSH_TARGET}:${remote_ko}/ (preserving cluster kubeconfig dirs)"
  rsync "${rsync_flags[@]}" "${ANSIBLE_REPO}"/*.yml "${SSH_TARGET}:${remote_ko}/"
  rsync "${role_rsync_flags[@]}" "${ANSIBLE_REPO}/roles/" "${SSH_TARGET}:${remote_ko}/roles/"

  if [[ "$DRY_RUN" == "true" ]]; then
    return 0
  fi

  log "Running ansible-playbook --syntax-check inside kubeoperator_kobe"
  ssh_bash <<'EOF'
set -euo pipefail
docker exec kubeoperator_kobe sh -c '
  set -eu
  cd /var/kobe/data/project/ko
  for pb in 92-upgrade-rolling-etcd.yml 92-upgrade-rolling-node.yml 94-backup-cluster.yml 98-migrate-runtime.yml; do
    echo "Checking $pb ..."
    ansible-playbook -i "localhost," -e @variables.yml --syntax-check "$pb"
  done
'
EOF
  log "Playbooks synced and syntax-checked cleanly."
}

cmd_push_images() {
  require_target_host
  log "Transferring ${SERVER_IMAGE} and ${UI_IMAGE} to ${SSH_TARGET}"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] docker save ${SERVER_IMAGE} ${UI_IMAGE} | gzip | ssh ${SSH_TARGET} 'gunzip | docker load'"
    return 0
  fi
  docker image inspect "${SERVER_IMAGE}" >/dev/null 2>&1 || die "Local image not found: ${SERVER_IMAGE} (run build first)"
  docker image inspect "${UI_IMAGE}" >/dev/null 2>&1 || die "Local image not found: ${UI_IMAGE} (run build first)"
  docker save "${SERVER_IMAGE}" "${UI_IMAGE}" | gzip -1 | ssh -o BatchMode=yes "$SSH_TARGET" 'bash -c "gunzip | docker load"'
  log "Images loaded on ${SSH_TARGET}."
}

cmd_deploy() {
  require_target_host
  log "Deploying ${SERVER_IMAGE} & ${UI_IMAGE} via ${KO_REMOTE_DIR}/docker-compose.override.yml on ${SSH_TARGET}"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] Write docker-compose.override.yml, docker-compose up -d server ui, restart nginx, verify"
    return 0
  fi

  ssh_bash <<EOF
set -euo pipefail
cd "${KO_REMOTE_DIR}"
cat > docker-compose.override.yml <<'YAML'
version: "2.2"
services:
  server:
    image: ${SERVER_IMAGE}
  ui:
    image: ${UI_IMAGE}
YAML

docker-compose up -d server ui
echo "[remote] Waiting for kubeoperator_server to become healthy..."
for i in \$(seq 1 36); do
  status=\$(docker inspect -f '{{.State.Health.Status}}' kubeoperator_server 2>/dev/null || echo "starting")
  if [ "\$status" = "healthy" ]; then
    echo "[remote] kubeoperator_server is healthy."
    break
  fi
  if [ "\$i" -eq 36 ]; then
    echo "[remote] ERROR: kubeoperator_server did not become healthy in time (status=\$status)" >&2
    docker logs --tail 80 kubeoperator_server >&2 || true
    exit 1
  fi
  sleep 5
done

echo "[remote] Restarting kubeoperator_nginx to refresh upstream container IPs..."
docker-compose restart nginx
sleep 3
docker-compose ps server ui nginx kobe
EOF

  cmd_verify
}

cmd_verify() {
  require_target_host
  log "Running post-deploy smoke verification against ${SSH_TARGET}"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] Verify /api/v1/health, /ui/, /proxy/ 401 auth guard, schema_migrations>=141, and manifests"
    return 0
  fi

  ssh_bash <<'EOF'
set -euo pipefail
echo "=== 1. Health endpoint ==="
curl -fsS http://127.0.0.1/api/v1/health && echo ""

echo "=== 2. UI index check ==="
ui_code=$(curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1/ui/)
echo "GET /ui/ -> HTTP $ui_code"
test "$ui_code" = "200"

echo "=== 3. Proxy auth hardening check (unauthenticated must NOT succeed) ==="
proxy_code=$(curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1/proxy/kubernetes/nonexistent/api/v1/nodes)
echo "Unauth GET /proxy/kubernetes/... -> HTTP $proxy_code"
test "$proxy_code" = "401"

echo "=== 4. DB migration version & K8s 1.21-1.38 manifests ==="
docker exec kubeoperator_mysql sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" ko -e "SELECT version, dirty FROM schema_migrations; SELECT name, is_active FROM ko_cluster_manifest WHERE name >= '\''v1.21'\'' ORDER BY name;"'

echo "=== 5. Verify rolling upgrade playbooks present in kobe ==="
docker exec kubeoperator_kobe sh -c 'ls -1 /var/kobe/data/project/ko/92-upgrade-rolling-*.yml /var/kobe/data/project/ko/98-migrate-runtime.yml'

echo "ALL SMOKE CHECKS PASSED."
EOF
}

cmd_rollback() {
  require_target_host
  log "Rolling back server & ui on ${SSH_TARGET} to original v3.16.4 images"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] Remove docker-compose.override.yml, restore playbooks (if --backup-id set), recreate server/ui, restart nginx"
    return 0
  fi

  ssh_bash <<EOF
set -euo pipefail
cd "${KO_REMOTE_DIR}"
if [ -f docker-compose.override.yml ]; then
  mv -f docker-compose.override.yml "docker-compose.override.yml.rolledback.\$(date '+%Y%m%d-%H%M%S')"
fi

if [ -n "${ROLLBACK_BACKUP_ID}" ]; then
  bdir="${BACKUP_BASE}/${ROLLBACK_BACKUP_ID}"
  test -f "\${bdir}/kobe-ko.tar.gz" || { echo "Backup tarball not found: \${bdir}/kobe-ko.tar.gz" >&2; exit 1; }
  echo "[remote] Restoring kobe playbooks from \${bdir}/kobe-ko.tar.gz ..."
  rm -rf "${KO_REMOTE_DIR}/data/kobe/project/ko.prev"
  mv "${KO_REMOTE_DIR}/data/kobe/project/ko" "${KO_REMOTE_DIR}/data/kobe/project/ko.prev"
  tar -xzf "\${bdir}/kobe-ko.tar.gz" -C "${KO_REMOTE_DIR}/data/kobe/project"
  rm -rf "${KO_REMOTE_DIR}/data/kobe/project/ko.prev"
  echo "[remote] Note: MySQL migration 140 only adds inactive manifests and is backward-compatible with v3.16.4."
  echo "[remote] If you also wish to restore MySQL, run:"
  echo "  gunzip -c \${bdir}/ko.sql.gz | docker exec -i kubeoperator_mysql sh -c 'exec mysql -uroot -p\"\$MYSQL_ROOT_PASSWORD\" ko'"
fi

docker-compose up -d server ui
docker-compose restart nginx
sleep 5
docker-compose ps server ui nginx
curl -fsS http://127.0.0.1/api/v1/health && echo ""
echo "ROLLBACK COMPLETE."
EOF
}

case "$CMD" in
  build)          cmd_build ;;
  backup)         cmd_backup ;;
  sync-playbooks) cmd_sync_playbooks ;;
  push-images)    cmd_push_images ;;
  deploy)         cmd_deploy ;;
  verify)         cmd_verify ;;
  rollback)       cmd_rollback ;;
  all)
    cmd_build
    cmd_backup
    cmd_sync_playbooks
    cmd_push_images
    cmd_deploy
    ;;
  *)
    usage
    die "Unknown command: $CMD"
    ;;
esac
