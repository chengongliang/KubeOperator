#!/usr/bin/env bash
# sync-k8s-offline-bundle.sh
#
# Downloads Kubernetes binaries, offline control-plane/node image tarballs, and
# optional runtime/etcd/CNI artifacts, then uploads them to KubeOperator's local
# Nexus raw repository (`binary-k8s-raw`) using the exact directory layout
# expected by KubeAnsible (`ansible/variables.yml`).
#
# Credentials MUST be supplied via environment variables (never hardcoded):
#   NEXUS_USER=admin NEXUS_PASS='***' ./scripts/sync-k8s-offline-bundle.sh --k8s v1.28.15
#
# Examples:
#   # Dry-run plan for K8s v1.28.15 + etcd v3.5.12 + containerd 1.7.13
#   ./scripts/sync-k8s-offline-bundle.sh \
#     --k8s v1.28.15 --etcd v3.5.12 --containerd 1.7.13 --crictl v1.28.0 --runc v1.1.12 --cni v1.3.0 --dry-run
#
#   # Pull images from internal mirror (e.g. Harbor/Aliyun) and re-tag to canonical registry.k8s.io
#   NEXUS_USER=admin NEXUS_PASS='...' ./scripts/sync-k8s-offline-bundle.sh \
#     --k8s v1.28.15 \
#     --source-image-repo registry.aliyuncs.com/google_containers \
#     --nexus-url http://<ko-host>:8081/repository/binary-k8s-raw

set -euo pipefail

# Defaults
K8S_VERSION=""
ARCH="amd64"
NEXUS_RAW_URL="${NEXUS_RAW_URL:-}"
NEXUS_DOCKER_REGISTRY="${NEXUS_DOCKER_REGISTRY:-registry.kubeoperator.io:8082}"
K8S_DL_BASE="${K8S_DL_BASE:-https://dl.k8s.io/release}"
GITHUB_BASE="${GITHUB_BASE:-https://github.com}"
SOURCE_IMAGE_REPO=""
TARGET_IMAGE_REPO=""
ETCD_VERSION=""
CONTAINERD_VERSION=""
CRICTL_VERSION=""
RUNC_VERSION=""
CNI_VERSION=""
PAUSE_VERSION=""
WORK_DIR=""
KEEP_WORKDIR=false
DRY_RUN=false
SKIP_IMAGES=false
SKIP_K8S_BIN=false
SKIP_EXISTING=false
CONTAINER_CLI=""

usage() {
  cat <<'EOF'
Usage: sync-k8s-offline-bundle.sh [options]

Options:
  --k8s <version>                 Kubernetes version, e.g. v1.28.15 (required unless only syncing runtime/etcd)
  --arch <arch>                   Target CPU arch: amd64 | arm64 (default: amd64)
  --nexus-url <url>               Nexus hosted raw repo base URL
                                  (or set $NEXUS_RAW_URL, e.g. http://<ko-host>:8081/repository/binary-k8s-raw)
  --sandbox-registry <host:port>  Registry prefix used in containerd sandbox_image tag
                                  (default: registry.kubeoperator.io:8082)
  --k8s-dl-base <url>             Base URL for kubeadm/kubelet/kubectl binaries
                                  (default: https://dl.k8s.io/release)
  --github-base <url>             Base URL for GitHub releases (mirror override)
                                  (default: https://github.com)
  --source-image-repo <repo>      Registry/mirror to pull K8s images from (default: auto k8s.gcr.io or registry.k8s.io)
  --target-image-repo <repo>      Image repo tag written inside .tar archives (default: auto k8s.gcr.io <1.25, registry.k8s.io >=1.25)
  --pause-version <ver>           Override pause image tag (default: auto-matched to --k8s per ansible/variables.yml)
  --etcd <version>                Also sync etcd tarball, e.g. v3.5.12
  --containerd <version>          Also sync containerd tarball, e.g. 1.7.13 (no leading 'v')
  --crictl <version>              Also sync crictl tarball, e.g. v1.28.0
  --runc <version>                Also sync runc binary, e.g. v1.1.12
  --cni <version>                 Also sync CNI plugins tarball, e.g. v1.3.0
  --container-cli <docker|nerdctl|podman>
                                  Container CLI used to pull/tag/save images (default: auto-detect)
  --workdir <dir>                 Staging directory (default: temporary mktemp dir)
  --keep-workdir                  Do not remove staging directory on exit
  --skip-images                   Skip pulling and uploading K8s .tar container images
  --skip-k8s-bin                  Skip downloading and uploading k8s.tar.gz binaries
  --skip-existing                 Skip uploading files that already return HTTP 200 on Nexus
  --dry-run                       Print planned downloads, tags, and Nexus upload targets without executing
  -h, --help                      Show this help

Environment variables:
  NEXUS_USER                      Nexus username (required unless --dry-run)
  NEXUS_PASS                      Nexus password (required unless --dry-run)
EOF
}

log()  { printf '[%s] [INFO] %s\n'  "$(date '+%H:%M:%S')" "$*"; }
warn() { printf '[%s] [WARN] %s\n'  "$(date '+%H:%M:%S')" "$*" >&2; }
die()  { printf '[%s] [ERROR] %s\n' "$(date '+%H:%M:%S')" "$*" >&2; exit 1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --k8s)                K8S_VERSION="$2"; shift 2 ;;
    --arch)               ARCH="$2"; shift 2 ;;
    --nexus-url)          NEXUS_RAW_URL="${2%/}"; shift 2 ;;
    --sandbox-registry)   NEXUS_DOCKER_REGISTRY="${2%/}"; shift 2 ;;
    --k8s-dl-base)        K8S_DL_BASE="${2%/}"; shift 2 ;;
    --github-base)        GITHUB_BASE="${2%/}"; shift 2 ;;
    --source-image-repo)  SOURCE_IMAGE_REPO="${2%/}"; shift 2 ;;
    --target-image-repo)  TARGET_IMAGE_REPO="${2%/}"; shift 2 ;;
    --pause-version)      PAUSE_VERSION="$2"; shift 2 ;;
    --etcd)               ETCD_VERSION="$2"; shift 2 ;;
    --containerd)         CONTAINERD_VERSION="${2#v}"; shift 2 ;;
    --crictl)             CRICTL_VERSION="$2"; shift 2 ;;
    --runc)               RUNC_VERSION="$2"; shift 2 ;;
    --cni)                CNI_VERSION="$2"; shift 2 ;;
    --container-cli)      CONTAINER_CLI="$2"; shift 2 ;;
    --workdir)            WORK_DIR="$2"; KEEP_WORKDIR=true; shift 2 ;;
    --keep-workdir)       KEEP_WORKDIR=true; shift ;;
    --skip-images)        SKIP_IMAGES=true; shift ;;
    --skip-k8s-bin)       SKIP_K8S_BIN=true; shift ;;
    --skip-existing)      SKIP_EXISTING=true; shift ;;
    --dry-run)            DRY_RUN=true; shift ;;
    -h|--help)            usage; exit 0 ;;
    *)                    die "Unknown option: $1 (use --help)" ;;
  esac
done

if [[ -z "$K8S_VERSION" && -z "$ETCD_VERSION" && -z "$CONTAINERD_VERSION" && -z "$CRICTL_VERSION" && -z "$RUNC_VERSION" && -z "$CNI_VERSION" ]]; then
  usage
  die "Specify at least one artifact to sync (e.g. --k8s v1.28.15)."
fi

# Resolve K8s minor version for pause & canonical image registry defaults
resolve_k8s_defaults() {
  local ver="${K8S_VERSION#v}"
  local major minor
  IFS='.' read -r major minor _ <<< "$ver"
  if [[ -z "$major" || -z "$minor" ]]; then
    die "Invalid --k8s version '${K8S_VERSION}'; expected SemVer like v1.28.15"
  fi
  if [[ "$K8S_VERSION" != v* ]]; then
    K8S_VERSION="v${K8S_VERSION}"
  fi

  if [[ -z "$TARGET_IMAGE_REPO" ]]; then
    if (( major > 1 || minor >= 25 )); then
      TARGET_IMAGE_REPO="registry.k8s.io"
    else
      TARGET_IMAGE_REPO="k8s.gcr.io"
    fi
  fi
  if [[ -z "$SOURCE_IMAGE_REPO" ]]; then
    SOURCE_IMAGE_REPO="registry.k8s.io"
  fi

  # Must stay aligned with ansible/variables.yml pause_version
  if [[ -z "$PAUSE_VERSION" ]]; then
    if (( minor <= 21 )); then
      PAUSE_VERSION="3.2"
    elif (( minor == 22 )); then
      PAUSE_VERSION="3.5"
    elif (( minor == 23 )); then
      PAUSE_VERSION="3.6"
    elif (( minor == 24 )); then
      PAUSE_VERSION="3.7"
    elif (( minor <= 25 )); then
      PAUSE_VERSION="3.8"
    elif (( minor <= 30 )); then
      PAUSE_VERSION="3.9"
    else
      PAUSE_VERSION="3.10"
    fi
  fi
}

detect_container_cli() {
  if [[ -n "$CONTAINER_CLI" ]]; then
    command -v "$CONTAINER_CLI" >/dev/null 2>&1 || die "Requested container CLI '$CONTAINER_CLI' not found in PATH"
    return
  fi
  for cli in docker nerdctl podman; do
    if command -v "$cli" >/dev/null 2>&1; then
      CONTAINER_CLI="$cli"
      return
    fi
  done
  die "No container CLI (docker/nerdctl/podman) found; install one or pass --skip-images"
}

check_prereqs() {
  command -v curl >/dev/null 2>&1 || die "curl is required"
  command -v tar  >/dev/null 2>&1 || die "tar is required"
  if [[ "$DRY_RUN" == "true" ]]; then
    NEXUS_RAW_URL="${NEXUS_RAW_URL:-http://nexus.example.local:8081/repository/binary-k8s-raw}"
  else
    [[ -n "${NEXUS_RAW_URL:-}" ]] || die "NEXUS_RAW_URL or --nexus-url is required (e.g. http://<ko-host>:8081/repository/binary-k8s-raw)"
    [[ -n "${NEXUS_USER:-}" && -n "${NEXUS_PASS:-}" ]] || die "NEXUS_USER and NEXUS_PASS environment variables are required (or pass --dry-run)"
    if [[ -n "$K8S_VERSION" && "$SKIP_IMAGES" != "true" ]]; then
      detect_container_cli
    fi
  fi
}

download_file() {
  local url="$1"
  local dest="$2"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] download ${url} -> ${dest}"
    return 0
  fi
  mkdir -p "$(dirname "$dest")"
  log "Downloading ${url}"
  curl -fL --retry 3 --retry-delay 2 --connect-timeout 20 -o "$dest" "$url"
}

nexus_host_from_url() {
  local stripped="${NEXUS_RAW_URL#*://}"
  stripped="${stripped%%/*}"
  echo "${stripped%%:*}"
}

nexus_exists() {
  local rel_path="$1"
  local target_url="${NEXUS_RAW_URL}/${rel_path}"
  local host
  host="$(nexus_host_from_url)"
  local code
  code="$(curl -s --noproxy "$host" -o /dev/null -w '%{http_code}' --head "$target_url" || true)"
  [[ "$code" == "200" ]]
}

upload_nexus() {
  local local_file="$1"
  local rel_path="$2"
  local target_url="${NEXUS_RAW_URL}/${rel_path}"
  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] upload ${local_file} -> ${target_url}"
    return 0
  fi
  [[ -s "$local_file" ]] || die "Refusing to upload empty or missing file: ${local_file}"
  local host
  host="$(nexus_host_from_url)"
  log "Uploading $(basename "$local_file") -> ${target_url} (noproxy=${host})"
  curl -fsS --noproxy "$host" --retry 3 --retry-delay 2 \
    -u "${NEXUS_USER}:${NEXUS_PASS}" \
    --upload-file "$local_file" \
    "$target_url"
}

sync_k8s_binaries() {
  local k8s_dir="${WORK_DIR}/k8s"
  local tarball="${WORK_DIR}/k8s.tar.gz"
  local rel_path="k8s/${K8S_VERSION}/${ARCH}/k8s.tar.gz"

  if [[ "$SKIP_EXISTING" == "true" && "$DRY_RUN" != "true" ]] && nexus_exists "$rel_path"; then
    log "Already exists in Nexus, skipping: ${rel_path}"
    return 0
  fi

  if [[ "$DRY_RUN" == "true" ]]; then
    for bin in kubeadm kubelet kubectl; do
      log "[DRY-RUN] download ${K8S_DL_BASE}/${K8S_VERSION}/bin/linux/${ARCH}/${bin}"
    done
    log "[DRY-RUN] tar -czf ${tarball} -C ${WORK_DIR} k8s/{kubeadm,kubelet,kubectl}"
    upload_nexus "$tarball" "$rel_path"
    return 0
  fi

  mkdir -p "$k8s_dir"
  for bin in kubeadm kubelet kubectl; do
    download_file "${K8S_DL_BASE}/${K8S_VERSION}/bin/linux/${ARCH}/${bin}" "${k8s_dir}/${bin}"
    chmod 0755 "${k8s_dir}/${bin}"
  done
  log "Packaging k8s.tar.gz (layout: k8s/{kubeadm,kubelet,kubectl})"
  tar -czf "$tarball" -C "$WORK_DIR" k8s
  upload_nexus "$tarball" "$rel_path"
}

pull_retag_save_upload() {
  local src_img="$1"
  local tar_name="$2"
  shift 2
  local target_tags=("$@")
  local tar_path="${WORK_DIR}/${tar_name}"
  local rel_path="k8s/${K8S_VERSION}/${ARCH}/${tar_name}"

  if [[ "$SKIP_EXISTING" == "true" && "$DRY_RUN" != "true" ]] && nexus_exists "$rel_path"; then
    log "Already exists in Nexus, skipping: ${rel_path}"
    return 0
  fi

  if [[ "$DRY_RUN" == "true" ]]; then
    log "[DRY-RUN] pull ${src_img} (linux/${ARCH}) -> tag [${target_tags[*]}] -> save ${tar_path}"
    upload_nexus "$tar_path" "$rel_path"
    return 0
  fi

  log "Pulling ${src_img} (linux/${ARCH}) via ${CONTAINER_CLI}"
  "$CONTAINER_CLI" pull --platform "linux/${ARCH}" "$src_img"
  for t in "${target_tags[@]}"; do
    if [[ "$t" != "$src_img" ]]; then
      "$CONTAINER_CLI" tag "$src_img" "$t"
    fi
  done
  log "Saving ${target_tags[*]} -> ${tar_path}"
  "$CONTAINER_CLI" save -o "$tar_path" "${target_tags[@]}"
  upload_nexus "$tar_path" "$rel_path"
}

sync_k8s_images() {
  local components=(kube-apiserver kube-controller-manager kube-scheduler kube-proxy)
  for comp in "${components[@]}"; do
    local src="${SOURCE_IMAGE_REPO}/${comp}:${K8S_VERSION}"
    local dst="${TARGET_IMAGE_REPO}/${comp}:${K8S_VERSION}"
    pull_retag_save_upload "$src" "${comp}.tar" "$dst"
  done

  # Tag pause.tar with BOTH canonical K8s registry tag and KubeOperator's sandbox_image tag
  # so both kubeadm and containerd config.toml work fully offline without extra pulls.
  local pause_src="${SOURCE_IMAGE_REPO}/pause:${PAUSE_VERSION}"
  local pause_canonical="${TARGET_IMAGE_REPO}/pause:${PAUSE_VERSION}"
  local pause_sandbox="${NEXUS_DOCKER_REGISTRY}/kubeoperator/pause:${PAUSE_VERSION}"
  pull_retag_save_upload "$pause_src" "pause.tar" "$pause_canonical" "$pause_sandbox"
}

sync_one_raw_asset() {
  local url="$1"
  local fname="$2"
  local rel_path="$3"
  if [[ "$SKIP_EXISTING" == "true" && "$DRY_RUN" != "true" ]] && nexus_exists "$rel_path"; then
    log "Already exists in Nexus, skipping: ${rel_path}"
    return 0
  fi
  local dst="${WORK_DIR}/${fname}"
  download_file "$url" "$dst"
  upload_nexus "$dst" "$rel_path"
}

sync_optional_components() {
  if [[ -n "$ETCD_VERSION" ]]; then
    local v="${ETCD_VERSION}"
    [[ "$v" == v* ]] || v="v${v}"
    local fname="etcd-${v}-linux-${ARCH}.tar.gz"
    sync_one_raw_asset "${GITHUB_BASE}/etcd-io/etcd/releases/download/${v}/${fname}" "$fname" "etcd/${v}/${ARCH}/${fname}"
  fi

  if [[ -n "$CONTAINERD_VERSION" ]]; then
    local v="${CONTAINERD_VERSION#v}"
    local fname="containerd-${v}-linux-${ARCH}.tar.gz"
    sync_one_raw_asset "${GITHUB_BASE}/containerd/containerd/releases/download/v${v}/${fname}" "$fname" "containerd/${v}/${ARCH}/${fname}"
  fi

  if [[ -n "$CRICTL_VERSION" ]]; then
    local v="${CRICTL_VERSION}"
    [[ "$v" == v* ]] || v="v${v}"
    local fname="crictl-${v}-linux-${ARCH}.tar.gz"
    sync_one_raw_asset "${GITHUB_BASE}/kubernetes-sigs/cri-tools/releases/download/${v}/${fname}" "$fname" "crictl/${v}/${ARCH}/${fname}"
  fi

  if [[ -n "$RUNC_VERSION" ]]; then
    local v="${RUNC_VERSION}"
    [[ "$v" == v* ]] || v="v${v}"
    local fname="runc.${ARCH}"
    sync_one_raw_asset "${GITHUB_BASE}/opencontainers/runc/releases/download/${v}/${fname}" "$fname" "runc/${v}/${ARCH}/${fname}"
  fi

  if [[ -n "$CNI_VERSION" ]]; then
    local v="${CNI_VERSION}"
    [[ "$v" == v* ]] || v="v${v}"
    local fname="cni-plugins-linux-${ARCH}-${v}.tgz"
    sync_one_raw_asset "${GITHUB_BASE}/containernetworking/plugins/releases/download/${v}/${fname}" "$fname" "containernetworking/${v}/${ARCH}/${fname}"
  fi
}

main() {
  check_prereqs
  if [[ -n "$K8S_VERSION" ]]; then
    resolve_k8s_defaults
    log "K8s target=${K8S_VERSION} arch=${ARCH} source_repo=${SOURCE_IMAGE_REPO} target_repo=${TARGET_IMAGE_REPO} pause=${PAUSE_VERSION}"
  fi

  if [[ -z "$WORK_DIR" ]]; then
    WORK_DIR="$(mktemp -d -t ko-offline-sync-XXXXXX)"
  else
    mkdir -p "$WORK_DIR"
  fi
  cleanup() {
    if [[ "$KEEP_WORKDIR" != "true" && -n "$WORK_DIR" && -d "$WORK_DIR" ]]; then
      rm -rf "$WORK_DIR"
    fi
  }
  trap cleanup EXIT

  if [[ -n "$K8S_VERSION" ]]; then
    if [[ "$SKIP_K8S_BIN" != "true" ]]; then
      sync_k8s_binaries
    fi
    if [[ "$SKIP_IMAGES" != "true" ]]; then
      sync_k8s_images
    fi
  fi

  sync_optional_components
  log "Done."
}

main
