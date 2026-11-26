package main

type ProjectionEngine struct{}

func NewProjectionEngine() *ProjectionEngine {
	return &ProjectionEngine{}
}

func (p *ProjectionEngine) ProjectNodes(ids []string) int {
	return len(ids)
}
