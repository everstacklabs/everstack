package engine

import "testing"

func TestBuildGraphAcceptsSnakeAndCamelCaseEdgeHandles(t *testing.T) {
	tests := []struct {
		name       string
		edge       string
		wantSource string
		wantTarget string
	}{
		{
			name:       "snake case",
			edge:       `{"id":"edge","source":"start","target":"response","source_handle":"changed","target_handle":"in"}`,
			wantSource: "changed",
			wantTarget: "in",
		},
		{
			name:       "camel case fallback",
			edge:       `{"id":"edge","source":"start","target":"response","sourceHandle":"unchanged","targetHandle":"input"}`,
			wantSource: "unchanged",
			wantTarget: "input",
		},
		{
			name:       "snake case wins",
			edge:       `{"id":"edge","source":"start","target":"response","source_handle":"out","sourceHandle":"changed","target_handle":"in","targetHandle":"other"}`,
			wantSource: "out",
			wantTarget: "in",
		},
	}

	nodes := []byte(`[{"id":"start","type":"start"},{"id":"response","type":"response"}]`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			graph, err := BuildGraph(nodes, []byte("["+tt.edge+"]"))
			if err != nil {
				t.Fatalf("BuildGraph() error = %v", err)
			}
			if len(graph.Edges) != 1 {
				t.Fatalf("len(Edges) = %d, want 1", len(graph.Edges))
			}
			if got := graph.Edges[0].SourceHandle; got != tt.wantSource {
				t.Errorf("SourceHandle = %q, want %q", got, tt.wantSource)
			}
			if got := graph.Edges[0].TargetHandle; got != tt.wantTarget {
				t.Errorf("TargetHandle = %q, want %q", got, tt.wantTarget)
			}
		})
	}
}
