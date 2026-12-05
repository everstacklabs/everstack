package traces

import (
	"reflect"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/query"
)

func TestTraceTreeRetainsDisconnectedSubtrees(t *testing.T) {
	for _, noRoot := range []bool{false, true} {
		t.Run(map[bool]string{false: "with root", true: "no root"}[noRoot], func(t *testing.T) {
			start := time.Unix(1, 0)
			spans := []query.SpanReadModel{
				{TraceID: "trace", SpanID: "first", Timestamp: start, Duration: 10},
				{TraceID: "trace", SpanID: "orphan", ParentSpanID: "missing", Timestamp: start.Add(time.Second), Duration: 20},
				{TraceID: "trace", SpanID: "leaf", ParentSpanID: "orphan", Timestamp: start.Add(2 * time.Second), Duration: 30},
			}
			if noRoot {
				spans[0].ParentSpanID = "also-missing"
			}
			root := buildTraceTree(spans)
			if root.Span.SpanID != "" || len(root.Children) != 2 {
				t.Fatalf("expected invisible root containing both roots: %+v", root)
			}
			if root.Span.Duration != (2*time.Second + 30).Nanoseconds() {
				t.Fatalf("container duration = %d", root.Span.Duration)
			}
			got := map[string]string{}
			var walk func(*query.SpanTreeNode)
			walk = func(n *query.SpanTreeNode) {
				if n.Span.SpanID != "" {
					if _, duplicate := got[n.Span.SpanID]; duplicate {
						t.Fatal("duplicate span or cycle")
					}
					got[n.Span.SpanID] = n.Span.ParentSpanID
				}
				for _, child := range n.Children {
					walk(child)
				}
			}
			walk(root)
			want := map[string]string{"first": spans[0].ParentSpanID, "orphan": "missing", "leaf": "orphan"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("spans = %v, want %v", got, want)
			}
			if root.Children[1].Children[0].Span.SpanID != "leaf" {
				t.Fatal("orphan subtree lost")
			}
		})
	}
}

func TestTraceTreeKeepsSingleRootAndBreaksCycles(t *testing.T) {
	if buildTraceTree(nil) != nil {
		t.Fatal("empty input must have no tree")
	}
	single := buildTraceTree([]query.SpanReadModel{{SpanID: "root"}, {SpanID: "child", ParentSpanID: "root"}})
	if single.Span.SpanID != "root" || len(single.Children) != 1 {
		t.Fatal("ordinary tree changed")
	}
	cycle := buildTraceTree([]query.SpanReadModel{{SpanID: "a", ParentSpanID: "b"}, {SpanID: "b", ParentSpanID: "a"}, {SpanID: "self", ParentSpanID: "self"}})
	if len(cycle.Children) != 3 {
		t.Fatal("cyclic spans must all remain reachable")
	}
}
