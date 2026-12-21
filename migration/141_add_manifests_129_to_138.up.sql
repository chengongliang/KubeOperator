-- Add Kubernetes v1.29.15 through v1.38.0 (latest stable) cluster manifests (inactive by default).
-- Administrators should sync the corresponding offline binaries & images to Nexus
-- (e.g. via scripts/sync-k8s-offline-bundle.sh --k8s v1.38.0 --with-recommended-deps) before activating each manifest.
--
-- Key cross-version upgrade notes:
-- - v1.29+: flowcontrol.apiserver.k8s.io/v1beta2 removed; KubeProxy udpIdleTimeout removed
-- - v1.30+: kubeadm upgrade apply uses in-cluster kubeadm-config ConfigMap (UpgradeConfiguration)
-- - v1.31+: kubeadm migrates to kubeadm.k8s.io/v1beta4; pause updated to 3.10
-- - v1.32+: containerd upgrades 1.7.36 -> 2.0.14 (config.toml v3 + /etc/containerd/certs.d)
-- - v1.33+: etcd bridges to v3.5.37 (>= v3.5.32 prerequisite before upgrading to etcd v3.6)
-- - v1.34+: etcd upgrades v3.5.37 -> v3.6.5 (v2store removed, etcdutl required); pause updated to 3.10.1
-- - v1.35+: cgroup v1 deprecated & failCgroupV1=true by default; containerd upgrades 2.0.14 -> 2.3.8 (LTS)
-- - v1.36+: pause updated to 3.10.2
-- - v1.37+: kubeadm.k8s.io/v1beta3 removed (v1beta4 required); etcd upgrades v3.6.8 -> v3.7.0
-- - v1.38+: latest stable release (v1.38.0), etcd v3.7.3, containerd 2.4.3

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.29.15-ko1',
    'v1.29.15',
    '[{"name":"kubernetes","version":"v1.29.15"},{"name":"etcd","version":"v3.5.16"},{"name":"containerd","version":"1.7.36"}]',
    '[{"name":"calico","version":"v3.27.5"},{"name":"flanneld","version":"v0.25.7"},{"name":"cilium","version":"v1.15.12"}]',
    '[{"name":"gatekeeper","version":"v3.16.3"},{"name":"loki","version":"v3.0.0"},{"name":"kubeapps","version":"2.10.0"},{"name":"prometheus","version":"2.52.0"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"10.4.5"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.3.0"},{"name":"rook-ceph","version":"v1.14.11"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.29.3"}]',
    '[{"name":"coredns","version":"1.11.1"},{"name":"dns-cache","version":"1.23.1"},{"name":"traefik","version":"v2.11.8"},{"name":"ingress-nginx","version":"v1.10.6"},{"name":"metrics-server","version":"v0.7.2"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.15.4"},{"name":"istio","version":"v1.22.8"},{"name":"npd","version":"v0.8.19"},{"name":"metallb","version":"v0.14.8"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.29.15-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.30.14-ko1',
    'v1.30.14',
    '[{"name":"kubernetes","version":"v1.30.14"},{"name":"etcd","version":"v3.5.16"},{"name":"containerd","version":"1.7.36"}]',
    '[{"name":"calico","version":"v3.28.3"},{"name":"flanneld","version":"v0.26.2"},{"name":"cilium","version":"v1.16.6"}]',
    '[{"name":"gatekeeper","version":"v3.17.1"},{"name":"loki","version":"v3.1.1"},{"name":"kubeapps","version":"2.11.0"},{"name":"prometheus","version":"2.54.1"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"11.2.2"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.3.1"},{"name":"rook-ceph","version":"v1.15.8"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.30.3"}]',
    '[{"name":"coredns","version":"1.11.3"},{"name":"dns-cache","version":"1.24.0"},{"name":"traefik","version":"v3.1.6"},{"name":"ingress-nginx","version":"v1.11.4"},{"name":"metrics-server","version":"v0.7.2"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.16.4"},{"name":"istio","version":"v1.23.5"},{"name":"npd","version":"v0.8.20"},{"name":"metallb","version":"v0.14.9"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.30.14-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.31.14-ko1',
    'v1.31.14',
    '[{"name":"kubernetes","version":"v1.31.14"},{"name":"etcd","version":"v3.5.24"},{"name":"containerd","version":"1.7.36"}]',
    '[{"name":"calico","version":"v3.29.3"},{"name":"flanneld","version":"v0.26.7"},{"name":"cilium","version":"v1.17.3"}]',
    '[{"name":"gatekeeper","version":"v3.18.2"},{"name":"loki","version":"v3.2.2"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"2.55.1"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"11.4.0"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.4.0"},{"name":"rook-ceph","version":"v1.16.6"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.31.3"}]',
    '[{"name":"coredns","version":"1.11.3"},{"name":"dns-cache","version":"1.25.0"},{"name":"traefik","version":"v3.2.5"},{"name":"ingress-nginx","version":"v1.12.1"},{"name":"metrics-server","version":"v0.7.2"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.17.3"},{"name":"istio","version":"v1.24.5"},{"name":"npd","version":"v0.8.20"},{"name":"metallb","version":"v0.14.9"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.31.14-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.32.13-ko1',
    'v1.32.13',
    '[{"name":"kubernetes","version":"v1.32.13"},{"name":"etcd","version":"v3.5.24"},{"name":"containerd","version":"2.0.14"}]',
    '[{"name":"calico","version":"v3.29.4"},{"name":"flanneld","version":"v0.27.0"},{"name":"cilium","version":"v1.17.6"}]',
    '[{"name":"gatekeeper","version":"v3.19.1"},{"name":"loki","version":"v3.3.2"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.2.1"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v2.8.3"},{"name":"grafana","version":"11.6.0"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.4.1"},{"name":"rook-ceph","version":"v1.17.4"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.32.2"}]',
    '[{"name":"coredns","version":"1.11.3"},{"name":"dns-cache","version":"1.25.0"},{"name":"traefik","version":"v3.3.6"},{"name":"ingress-nginx","version":"v1.12.3"},{"name":"metrics-server","version":"v0.8.0"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.18.4"},{"name":"istio","version":"v1.25.4"},{"name":"npd","version":"v0.8.21"},{"name":"metallb","version":"v0.15.2"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.32.13-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.33.13-ko1',
    'v1.33.13',
    '[{"name":"kubernetes","version":"v1.33.13"},{"name":"etcd","version":"v3.5.37"},{"name":"containerd","version":"2.0.14"}]',
    '[{"name":"calico","version":"v3.30.3"},{"name":"flanneld","version":"v0.27.3"},{"name":"cilium","version":"v1.18.2"}]',
    '[{"name":"gatekeeper","version":"v3.19.2"},{"name":"loki","version":"v3.4.2"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.4.2"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v3.0.0"},{"name":"grafana","version":"12.0.2"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.4.2"},{"name":"rook-ceph","version":"v1.18.3"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.33.1"}]',
    '[{"name":"coredns","version":"1.12.0"},{"name":"dns-cache","version":"1.25.0"},{"name":"traefik","version":"v3.4.4"},{"name":"ingress-nginx","version":"v1.13.1"},{"name":"metrics-server","version":"v0.8.0"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.19.0"},{"name":"istio","version":"v1.26.3"},{"name":"npd","version":"v1.33.0"},{"name":"metallb","version":"v0.15.2"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.33.13-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.34.13-ko1',
    'v1.34.13',
    '[{"name":"kubernetes","version":"v1.34.13"},{"name":"etcd","version":"v3.6.5"},{"name":"containerd","version":"2.0.14"}]',
    '[{"name":"calico","version":"v3.30.5"},{"name":"flanneld","version":"v0.27.4"},{"name":"cilium","version":"v1.18.5"}]',
    '[{"name":"gatekeeper","version":"v3.20.1"},{"name":"loki","version":"v3.5.3"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.5.0"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v3.0.0"},{"name":"grafana","version":"12.1.1"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.5.0"},{"name":"rook-ceph","version":"v1.18.8"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.34.1"}]',
    '[{"name":"coredns","version":"1.12.1"},{"name":"dns-cache","version":"1.25.1"},{"name":"traefik","version":"v3.5.2"},{"name":"ingress-nginx","version":"v1.13.4"},{"name":"metrics-server","version":"v0.8.1"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.19.4"},{"name":"istio","version":"v1.27.3"},{"name":"npd","version":"v1.34.0"},{"name":"metallb","version":"v0.15.3"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.34.13-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.35.12-ko1',
    'v1.35.12',
    '[{"name":"kubernetes","version":"v1.35.12"},{"name":"etcd","version":"v3.6.6"},{"name":"containerd","version":"2.3.8"}]',
    '[{"name":"calico","version":"v3.31.3"},{"name":"flanneld","version":"v0.28.1"},{"name":"cilium","version":"v1.19.2"}]',
    '[{"name":"gatekeeper","version":"v3.20.2"},{"name":"loki","version":"v3.5.7"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.7.3"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v3.0.0"},{"name":"grafana","version":"12.2.1"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.5.1"},{"name":"rook-ceph","version":"v1.19.6"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.35.1"}]',
    '[{"name":"coredns","version":"1.13.1"},{"name":"dns-cache","version":"1.25.2"},{"name":"traefik","version":"v3.6.2"},{"name":"ingress-nginx","version":"v1.14.2"},{"name":"metrics-server","version":"v0.8.1"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.20.4"},{"name":"istio","version":"v1.28.3"},{"name":"npd","version":"v1.35.0"},{"name":"metallb","version":"v0.15.3"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.35.12-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.36.8-ko1',
    'v1.36.8',
    '[{"name":"kubernetes","version":"v1.36.8"},{"name":"etcd","version":"v3.6.8"},{"name":"containerd","version":"2.3.8"}]',
    '[{"name":"calico","version":"v3.32.2"},{"name":"flanneld","version":"v0.28.3"},{"name":"cilium","version":"v1.19.6"}]',
    '[{"name":"gatekeeper","version":"v3.21.1"},{"name":"loki","version":"v3.6.4"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.9.1"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v3.0.0"},{"name":"grafana","version":"12.3.2"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.6.0"},{"name":"rook-ceph","version":"v1.20.4"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.36.0"}]',
    '[{"name":"coredns","version":"1.14.2"},{"name":"dns-cache","version":"1.26.0"},{"name":"traefik","version":"v3.6.6"},{"name":"ingress-nginx","version":"v1.14.4"},{"name":"metrics-server","version":"v0.9.0"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.21.4"},{"name":"istio","version":"v1.30.2"},{"name":"npd","version":"v1.36.0"},{"name":"metallb","version":"v0.16.0"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.36.8-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.37.4-ko1',
    'v1.37.4',
    '[{"name":"kubernetes","version":"v1.37.4"},{"name":"etcd","version":"v3.7.0"},{"name":"containerd","version":"2.3.8"}]',
    '[{"name":"calico","version":"v3.32.4"},{"name":"flanneld","version":"v0.28.4"},{"name":"cilium","version":"v1.20.3"}]',
    '[{"name":"gatekeeper","version":"v3.21.2"},{"name":"loki","version":"v3.6.7"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.10.0"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v3.0.0"},{"name":"grafana","version":"12.4.0"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.6.1"},{"name":"rook-ceph","version":"v1.21.2"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.37.0"}]',
    '[{"name":"coredns","version":"1.14.6"},{"name":"dns-cache","version":"1.26.0"},{"name":"traefik","version":"v3.6.8"},{"name":"ingress-nginx","version":"v1.15.0"},{"name":"metrics-server","version":"v0.9.1"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.22.2"},{"name":"istio","version":"v1.31.2"},{"name":"npd","version":"v1.37.0"},{"name":"metallb","version":"v0.16.1"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.37.4-ko1'
);

INSERT INTO `ko_cluster_manifest` (
    `id`, `name`, `version`, `core_vars`, `network_vars`, `tool_vars`,
    `storage_vars`, `other_vars`, `created_at`, `updated_at`, `is_active`
)
SELECT
    UUID(),
    'v1.38.0-ko1',
    'v1.38.0',
    '[{"name":"kubernetes","version":"v1.38.0"},{"name":"etcd","version":"v3.7.3"},{"name":"containerd","version":"2.4.3"}]',
    '[{"name":"calico","version":"v3.33.1"},{"name":"flanneld","version":"v0.29.0"},{"name":"cilium","version":"v1.20.6"}]',
    '[{"name":"gatekeeper","version":"v3.22.0"},{"name":"loki","version":"v3.7.0"},{"name":"kubeapps","version":"2.12.0"},{"name":"prometheus","version":"3.10.2"},{"name":"chartmuseum","version":"v0.16.2"},{"name":"registry","version":"v3.0.0"},{"name":"grafana","version":"12.4.2"},{"name":"logging","version":"v7.6.2"}]',
    '[{"name":"external-ceph-block","version":"v2.1.1-k8s1.11"},{"name":"external-cephfs","version":"v2.1.0-k8s1.11"},{"name":"nfs","version":"v3.1.0-k8s1.11"},{"name":"vsphere","version":"v3.6.1"},{"name":"rook-ceph","version":"v1.21.5"},{"name":"oceanstor","version":"v2.2.9"},{"name":"cinder","version":"v1.38.0"}]',
    '[{"name":"coredns","version":"1.15.0"},{"name":"dns-cache","version":"1.26.0"},{"name":"traefik","version":"v3.6.9"},{"name":"ingress-nginx","version":"v1.15.1"},{"name":"metrics-server","version":"v0.9.2"},{"name":"helm-v2","version":"v2.17.0"},{"name":"helm-v3","version":"v3.22.2"},{"name":"istio","version":"v1.32.2"},{"name":"npd","version":"v1.37.0"},{"name":"metallb","version":"v0.16.2"}]',
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    DATE_ADD(NOW(), INTERVAL 8 HOUR),
    0
FROM DUAL
WHERE NOT EXISTS (
    SELECT 1 FROM `ko_cluster_manifest` WHERE `name` = 'v1.38.0-ko1'
);
