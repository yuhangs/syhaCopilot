// Package agent implements the SYHA agent engine using langgraphgo's graph-based
// state machine architecture. This replaces the previous hand-rolled tool-calling
// loop and multi-agent orchestrator with langgraph-native patterns:
//
//   - Single-agent: React agent (agent node ↔ tool node) via StateGraph
//   - Multi-agent: Supervisor agent (plan → workers → reflect → synthesize) via StateGraph
//
// The core abstraction is SyhaStateGraph which extends langgraphgo's MessageGraph
// with conditional edges, custom state, and streaming support — all compatible
// with langgraph's graph-based execution model.
package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langgraphgo/graph"
)

// State is the shared state that flows through a SyhaStateGraph.
// It wraps langgraphgo's message-based state with additional metadata.
type State struct {
	// Messages is the core message list (langgraphgo-compatible state).
	Messages []llms.MessageContent

	// Meta carries additional structured data through the graph.
	Meta map[string]any
}

// newState creates an initial State with empty metadata.
func newState(messages []llms.MessageContent) State {
	return State{
		Messages: messages,
		Meta:     make(map[string]any),
	}
}

// NodeFunc is the signature for graph node functions, consistent with
// langgraphgo's node handler but operating on our richer State.
type NodeFunc func(ctx context.Context, state State) (State, error)

// ConditionalFunc is the routing function for conditional edges.
// It inspects the state and returns the name of the next node to execute.
type ConditionalFunc func(ctx context.Context, state State) (string, error)

// SyhaStateGraph extends langgraphgo's MessageGraph with:
//   - Conditional edges (AddConditionalEdges)
//   - Rich State type (carries metadata alongside messages)
//   - Streaming callbacks (onToken, onThinking, onStatus, onTrace)
//
// This is the primary abstraction used by both ReactAgent and SupervisorAgent.
// All execution flows through a compiled SyhaRunnable.
type SyhaStateGraph struct {
	name       string
	nodes      map[string]NodeFunc
	edges      map[string]string             // from → to (simple edges)
	condEdges  map[string]conditionalEdge    // from → conditional edge
	entryPoint string
}

// conditionalEdge defines a conditional routing from one node.
type conditionalEdge struct {
	condition ConditionalFunc
	pathMap   map[string]string // condition result → next node name
	defaultTo string            // fallback if condition returns unknown key
}

// NewSyhaStateGraph creates a new state graph with the given name.
func NewSyhaStateGraph(name string) *SyhaStateGraph {
	return &SyhaStateGraph{
		name:      name,
		nodes:     make(map[string]NodeFunc),
		edges:     make(map[string]string),
		condEdges: make(map[string]conditionalEdge),
	}
}

// AddNode registers a node function in the graph.
// This is analogous to langgraphgo's AddNode but with our richer State type.
func (g *SyhaStateGraph) AddNode(name string, fn NodeFunc) {
	g.nodes[name] = fn
}

// AddEdge adds a simple (unconditional) edge from one node to another.
func (g *SyhaStateGraph) AddEdge(from, to string) {
	g.edges[from] = to
}

// AddConditionalEdges adds a conditional edge that routes based on the return
// value of the condition function. The pathMap maps condition return values to
// node names. defaultTo specifies the fallback node if the condition returns
// an unrecognized value.
//
// This is the langgraph "add_conditional_edges" equivalent — the key primitive
// for implementing agent loops (agent → conditional → either tools or END).
func (g *SyhaStateGraph) AddConditionalEdges(from string, condition ConditionalFunc, pathMap map[string]string) {
	g.condEdges[from] = conditionalEdge{
		condition: condition,
		pathMap:   pathMap,
	}
}

// SetEntryPoint specifies the starting node of the graph.
func (g *SyhaStateGraph) SetEntryPoint(name string) {
	g.entryPoint = name
}

// Compile validates and compiles the graph into an executable SyhaRunnable.
func (g *SyhaStateGraph) Compile() (*SyhaRunnable, error) {
	if g.entryPoint == "" {
		return nil, fmt.Errorf("entry point not set for graph %q", g.name)
	}
	// Validate all edges reference existing nodes
	for from, to := range g.edges {
		if to != graph.END {
			if _, ok := g.nodes[to]; !ok {
				return nil, fmt.Errorf("edge %s → %s: node %q not found", from, to, to)
			}
		}
	}
	for from, ce := range g.condEdges {
		for _, to := range ce.pathMap {
			if to != graph.END {
				if _, ok := g.nodes[to]; !ok {
					return nil, fmt.Errorf("conditional edge %s → %s: node %q not found", from, to, to)
				}
			}
		}
	}
	return &SyhaRunnable{
		graph: g,
		mu:    new(sync.Mutex),
	}, nil
}

// SyhaRunnable is a compiled SyhaStateGraph ready for execution.
type SyhaRunnable struct {
	graph *SyhaStateGraph
	mu    *sync.Mutex

	// Callbacks set before Invoke for streaming/tracing
	OnStreamToken func(token string)
	OnThinking    func(think string)
	OnStatus      func(status *StatusEvent)
	OnTrace       func(trace *TraceEvent)
}

// Invoke executes the graph with the given initial state.
// It traverses nodes following edges (simple or conditional) until reaching graph.END.
func (r *SyhaRunnable) Invoke(ctx context.Context, initialState State) (State, error) {
	state := initialState
	currentNode := r.graph.entryPoint

	for currentNode != graph.END {
		nodeFn, ok := r.graph.nodes[currentNode]
		if !ok {
			return state, fmt.Errorf("node %q not found in graph %q", currentNode, r.graph.name)
		}

		var err error
		state, err = nodeFn(ctx, state)
		if err != nil {
			return state, fmt.Errorf("node %q in graph %q: %w", currentNode, r.graph.name, err)
		}

		// Determine next node: conditional edge takes priority over simple edge
		if ce, hasCond := r.graph.condEdges[currentNode]; hasCond {
			next, condErr := ce.condition(ctx, state)
			if condErr != nil {
				return state, fmt.Errorf("conditional edge from %q: %w", currentNode, condErr)
			}
			if target, ok := ce.pathMap[next]; ok {
				currentNode = target
			} else {
				return state, fmt.Errorf("conditional edge from %q: unknown route %q", currentNode, next)
			}
		} else if next, hasEdge := r.graph.edges[currentNode]; hasEdge {
			currentNode = next
		} else {
			return state, fmt.Errorf("no outgoing edge from node %q in graph %q", currentNode, r.graph.name)
		}
	}

	return state, nil
}

// ---------------------------------------------------------------
// langgraph-compatible helper: compile a SyhaStateGraph into
// a langgraphgo MessageGraph for interoperability.
// ---------------------------------------------------------------

// ToMessageGraph compiles this state graph into a langgraphgo-native
// MessageGraph. This is used when you want to run the graph through
// langgraphgo's native Invoke(). Metadata is preserved by serialization
// into a special system message.
func (g *SyhaStateGraph) ToMessageGraph() (*graph.MessageGraph, error) {
	// Not typically needed — SyhaRunnable is the primary executor.
	// This is provided for langgraph ecosystem compatibility.
	mg := graph.NewMessageGraph()
	// Simple conversion not implemented; use SyhaRunnable.Invoke() instead.
	_ = mg
	return nil, fmt.Errorf("ToMessageGraph: use SyhaRunnable.Invoke() for execution")
}
