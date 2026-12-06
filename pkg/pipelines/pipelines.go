// Package pipelines holds the GitHub Actions workflows and config files that install the services
// every Cuento server runs next to the backend: Sonic, Qdrant and nginx image hosting. They only use
// the DROPLET_IP and SSH_PRIVATE_KEY secrets, so single-forum and platform servers share them.
package pipelines

import "embed"

//go:embed sonic qdrant nginx-image-hosting
var files embed.FS

func mustRead(path string) string {
	data, err := files.ReadFile(path)
	if err != nil {
		panic("missing embedded pipeline: " + path)
	}
	return string(data)
}

var (
	SonicWorkflow    = mustRead("sonic/install.yml")
	SonicCfg         = mustRead("sonic/sonic.cfg")
	SonicService     = mustRead("sonic/sonic.service")
	QdrantWorkflow   = mustRead("qdrant/install.yml")
	QdrantService    = mustRead("qdrant/qdrant.service")
	NginxWorkflow    = mustRead("nginx-image-hosting/install.yml")
	NginxMainConf    = mustRead("nginx-image-hosting/nginx.conf")
	NginxSiteConf    = mustRead("nginx-image-hosting/image-hosting.conf")
	NginxServiceFile = mustRead("nginx-image-hosting/nginx-image-hosting.service")
)

// File is one file the CLI writes into a repo.
type File struct {
	Path, Content, CommitMsg string
}

// SupportFiles are the support workflows and their config files, at the paths the workflows expect
// in the backend repo.
func SupportFiles() []File {
	return []File{
		{".github/workflows/sonic.yml", SonicWorkflow, "Sonic install workflow"},
		{".github/sonic/sonic.cfg", SonicCfg, "Sonic config"},
		{".github/sonic/sonic.service", SonicService, "Sonic service file"},
		{".github/workflows/qdrant.yml", QdrantWorkflow, "Qdrant install workflow"},
		{".github/qdrant/qdrant.service", QdrantService, "Qdrant service file"},
		{".github/workflows/nginx-image-hosting.yml", NginxWorkflow, "nginx image hosting workflow"},
		{".github/nginx-image-hosting/nginx.conf", NginxMainConf, "nginx image hosting main config"},
		{".github/nginx-image-hosting/image-hosting.conf", NginxSiteConf, "nginx image hosting site config"},
		{".github/nginx-image-hosting/nginx-image-hosting.service", NginxServiceFile, "nginx image hosting service file"},
	}
}

// SupportWorkflows are the workflow file names to dispatch once the files are in place, in order.
var SupportWorkflows = []string{"sonic.yml", "qdrant.yml", "nginx-image-hosting.yml"}
