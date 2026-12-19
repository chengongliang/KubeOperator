package dto

type ClusterManifest struct {
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	IsActive    bool          `json:"isActive"`
	CoreVars    []NameVersion `json:"coreVars"`
	NetworkVars []NameVersion `json:"networkVars"`
	ToolVars    []NameVersion `json:"toolVars"`
	StorageVars []NameVersion `json:"storageVars"`
	OtherVars   []NameVersion `json:"otherVars"`
}

type ClusterManifestUpdate struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	IsActive bool   `json:"isActive"`
}

type NameVersion struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type ClusterManifestGroup struct {
	LargeVersion     string            `json:"largeVersion"`
	ClusterManifests []ClusterManifest `json:"clusterManifests"`
}

func (c ClusterManifest) GetVars() map[string]string {
	vars := make(map[string]string)
	for _, v := range c.CoreVars {
		switch v.Name {
		case "kubernetes", "version":
			vars["kube_version"] = v.Version
		case "docker":
			vars["docker_version"] = v.Version
		case "etcd":
			vars["etcd_version"] = v.Version
		case "containerd":
			vars["containerd_version"] = v.Version
		}
	}
	for _, v := range c.NetworkVars {
		switch v.Name {
		case "calico":
			vars["calico_version"] = v.Version
		case "flanneld":
			vars["flannel_version"] = v.Version
		case "cilium":
			vars["cilium_version"] = v.Version
		}
	}
	for _, v := range c.OtherVars {
		switch v.Name {
		case "coredns":
			vars["coredns_version"] = v.Version
		case "dns-cache":
			vars["dns_cache_version"] = v.Version
		case "helm-v2":
			vars["helm_v2_version"] = v.Version
		case "helm-v3":
			vars["helm_v3_version"] = v.Version
		case "ingress-nginx":
			vars["nginx_ingress_version"] = v.Version
		case "traefik":
			vars["traefik_ingress_version"] = v.Version
		case "metrics-server":
			vars["metrics_server_version"] = v.Version
		case "npd":
			vars["npd_version"] = v.Version
		case "metallb":
			vars["metallb_version"] = v.Version
		}
	}
	return vars
}
