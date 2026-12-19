-- Add Kubernetes v1.21.14 through v1.28.15 cluster manifests (inactive by default).
-- Administrators should sync the corresponding offline binaries & images to Nexus
-- (e.g. via scripts/sync-k8s-offline-bundle.sh) before activating each manifest.
-- Note: Kubernetes >= v1.24 removes dockershim; clusters must migrate from docker
-- to containerd prior to upgrading to v1.24+.

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.21.14-ko1',
    'v1.21.14',
    '[{"name":"kubernetes","version":"v1.21.14"},{"name":"docker","version":"20.10.12"},{"name":"etcd","version":"v3.4.14"},{"name":"containerd","version":"1.6.0"}]',
    '[{"name":"calico","version":"v3.21.4"},{"name":"flanneld","version":"v0.15.1"},{"name":"cilium","version":"v1.10.13"}]',
    '[{"name":"gatekeeper","version":"v3.7.0"},{"name":"loki","version":"v2.1.0"},{"name":"kubeapps","version":"2.4.2"},{"name":"prometheus","version":"2.34.0"},{"name":"chartmuseum","version":"v0.12.0"},{"name":"registry","version":"v2.7.1"},{"name":"grafana","version":"8.3.1"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v2.5.1"},{"name":"rook-ceph","version":"v1.9.0"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.20.0"}]',
    '[{"name":"coredns","version":"1.8.0"},{"name":"dns-cache","version":"1.17.0"},{"name":"traefik","version":"v2.6.1"},{"name":"ingress-nginx","version":"v1.2.1"},{"name":"metrics-server","version":"v0.5.0"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.8.0"},{"name":"istio","version":"v1.11.8"},{"name":"npd","version":"v0.8.1"},{"name":"metallb","version":"v0.13.7"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.21.14-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.23.17-ko1',
    'v1.23.17',
    '[{"name":"kubernetes","version":"v1.23.17"},{"name":"docker","version":"20.10.24"},{"name":"etcd","version":"v3.5.6"},{"name":"containerd","version":"1.6.28"}]',
    '[{"name":"calico","version":"v3.24.6"},{"name":"flanneld","version":"v0.21.5"},{"name":"cilium","version":"v1.12.16"}]',
    '[{"name":"gatekeeper","version":"v3.10.0"},{"name":"loki","version":"v2.6.1"},{"name":"kubeapps","version":"2.4.2"},{"name":"prometheus","version":"2.40.7"},{"name":"chartmuseum","version":"v0.15.0"},{"name":"registry","version":"v2.8.1"},{"name":"grafana","version":"9.3.6"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v2.7.2"},{"name":"rook-ceph","version":"v1.10.11"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.23.4"}]',
    '[{"name":"coredns","version":"1.8.6"},{"name":"dns-cache","version":"1.21.1"},{"name":"traefik","version":"v2.9.6"},{"name":"ingress-nginx","version":"v1.5.1"},{"name":"metrics-server","version":"v0.6.2"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.11.3"},{"name":"istio","version":"v1.16.2"},{"name":"npd","version":"v0.8.12"},{"name":"metallb","version":"v0.13.7"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.23.17-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.24.17-ko1',
    'v1.24.17',
    '[{"name":"kubernetes","version":"v1.24.17"},{"name":"etcd","version":"v3.5.6"},{"name":"containerd","version":"1.6.28"}]',
    '[{"name":"calico","version":"v3.25.2"},{"name":"flanneld","version":"v0.22.0"},{"name":"cilium","version":"v1.13.10"}]',
    '[{"name":"gatekeeper","version":"v3.11.1"},{"name":"loki","version":"v2.8.2"},{"name":"kubeapps","version":"2.6.0"},{"name":"prometheus","version":"2.43.0"},{"name":"chartmuseum","version":"v0.15.0"},{"name":"registry","version":"v2.8.2"},{"name":"grafana","version":"9.5.3"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v2.7.2"},{"name":"rook-ceph","version":"v1.11.9"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.24.6"}]',
    '[{"name":"coredns","version":"1.8.6"},{"name":"dns-cache","version":"1.22.2"},{"name":"traefik","version":"v2.10.4"},{"name":"ingress-nginx","version":"v1.7.1"},{"name":"metrics-server","version":"v0.6.3"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.12.3"},{"name":"istio","version":"v1.17.5"},{"name":"npd","version":"v0.8.13"},{"name":"metallb","version":"v0.13.10"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.24.17-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.25.16-ko1',
    'v1.25.16',
    '[{"name":"kubernetes","version":"v1.25.16"},{"name":"etcd","version":"v3.5.9"},{"name":"containerd","version":"1.6.28"}]',
    '[{"name":"calico","version":"v3.25.2"},{"name":"flanneld","version":"v0.22.3"},{"name":"cilium","version":"v1.13.10"}]',
    '[{"name":"gatekeeper","version":"v3.12.0"},{"name":"loki","version":"v2.8.4"},{"name":"kubeapps","version":"2.7.0"},{"name":"prometheus","version":"2.45.0"},{"name":"chartmuseum","version":"v0.15.0"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"10.0.3"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.0.2"},{"name":"rook-ceph","version":"v1.11.11"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.25.6"}]',
    '[{"name":"coredns","version":"1.9.3"},{"name":"dns-cache","version":"1.22.2"},{"name":"traefik","version":"v2.10.5"},{"name":"ingress-nginx","version":"v1.8.2"},{"name":"metrics-server","version":"v0.6.4"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.12.3"},{"name":"istio","version":"v1.18.3"},{"name":"npd","version":"v0.8.14"},{"name":"metallb","version":"v0.13.11"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.25.16-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.26.15-ko1',
    'v1.26.15',
    '[{"name":"kubernetes","version":"v1.26.15"},{"name":"etcd","version":"v3.5.9"},{"name":"containerd","version":"1.6.28"}]',
    '[{"name":"calico","version":"v3.26.4"},{"name":"flanneld","version":"v0.23.0"},{"name":"cilium","version":"v1.14.6"}]',
    '[{"name":"gatekeeper","version":"v3.13.3"},{"name":"loki","version":"v2.9.2"},{"name":"kubeapps","version":"2.8.0"},{"name":"prometheus","version":"2.47.2"},{"name":"chartmuseum","version":"v0.16.0"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"10.1.5"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.1.2"},{"name":"rook-ceph","version":"v1.12.11"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.26.5"}]',
    '[{"name":"coredns","version":"1.9.3"},{"name":"dns-cache","version":"1.22.23"},{"name":"traefik","version":"v2.10.7"},{"name":"ingress-nginx","version":"v1.9.5"},{"name":"metrics-server","version":"v0.6.4"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.13.3"},{"name":"istio","version":"v1.19.6"},{"name":"npd","version":"v0.8.15"},{"name":"metallb","version":"v0.13.12"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.26.15-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.27.16-ko1',
    'v1.27.16',
    '[{"name":"kubernetes","version":"v1.27.16"},{"name":"etcd","version":"v3.5.12"},{"name":"containerd","version":"1.7.13"}]',
    '[{"name":"calico","version":"v3.26.4"},{"name":"flanneld","version":"v0.24.2"},{"name":"cilium","version":"v1.14.8"}]',
    '[{"name":"gatekeeper","version":"v3.14.0"},{"name":"loki","version":"v2.9.4"},{"name":"kubeapps","version":"2.9.0"},{"name":"prometheus","version":"2.48.1"},{"name":"chartmuseum","version":"v0.16.1"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"10.2.3"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.1.2"},{"name":"rook-ceph","version":"v1.13.5"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.27.5"}]',
    '[{"name":"coredns","version":"1.10.1"},{"name":"dns-cache","version":"1.22.28"},{"name":"traefik","version":"v2.11.0"},{"name":"ingress-nginx","version":"v1.9.6"},{"name":"metrics-server","version":"v0.7.0"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.14.2"},{"name":"istio","version":"v1.20.4"},{"name":"npd","version":"v0.8.15"},{"name":"metallb","version":"v0.14.3"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.27.16-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.28.15-ko1',
    'v1.28.15',
    '[{"name":"kubernetes","version":"v1.28.15"},{"name":"etcd","version":"v3.5.12"},{"name":"containerd","version":"1.7.13"}]',
    '[{"name":"calico","version":"v3.27.3"},{"name":"flanneld","version":"v0.25.1"},{"name":"cilium","version":"v1.15.6"}]',
    '[{"name":"gatekeeper","version":"v3.15.1"},{"name":"loki","version":"v2.9.8"},{"name":"kubeapps","version":"2.10.0"},{"name":"prometheus","version":"2.51.2"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"10.4.3"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.2.0"},{"name":"rook-ceph","version":"v1.14.4"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.28.4"}]',
    '[{"name":"coredns","version":"1.10.1"},{"name":"dns-cache","version":"1.23.1"},{"name":"traefik","version":"v2.11.4"},{"name":"ingress-nginx","version":"v1.10.1"},{"name":"metrics-server","version":"v0.7.1"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.14.4"},{"name":"istio","version":"v1.21.2"},{"name":"npd","version":"v0.8.18"},{"name":"metallb","version":"v0.14.5"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.28.15-ko1'
);
