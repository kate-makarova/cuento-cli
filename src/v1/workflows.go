package main

import (
	"embed"
	"strings"
)

//go:embed pipelines
var pipelinesFS embed.FS

func mustReadPipeline(path string) string {
	data, err := pipelinesFS.ReadFile(path)
	if err != nil {
		panic("missing embedded pipeline: " + path)
	}
	return string(data)
}

func mustReadPipelineTemplate(path, projectName string) string {
	return strings.ReplaceAll(mustReadPipeline(path), "__PROJECT_NAME__", projectName)
}

// ─── Deploy workflows ─────────────────────────────────────────────────────────

func backendWorkflow(projectName string) string {
	return mustReadPipelineTemplate("pipelines/backend/deploy.yml", projectName)
}

var devWorkflowDisabled = mustReadPipeline("pipelines/deploy-dev.yml")

func frontendWorkflow(projectName string) string {
	return mustReadPipelineTemplate("pipelines/frontend/deploy.yml", projectName)
}

func frontendMonitorWorkflow(projectName string) string {
	return mustReadPipelineTemplate("pipelines/frontend/monitor.yml", projectName)
}
