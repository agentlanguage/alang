package llm

import (
	"context"
	"strings"
)

// Router dispatches each request to a provider chosen by model name
// prefix, so agents in one program can mix model families.
type Router struct {
	Default Provider
	routes  []route
}

type route struct {
	prefix   string
	provider Provider
}

// NewRouter returns a router that sends unmatched models to def.
func NewRouter(def Provider) *Router { return &Router{Default: def} }

// Route sends models starting with prefix to p. The longest matching
// prefix wins.
func (r *Router) Route(prefix string, p Provider) *Router {
	r.routes = append(r.routes, route{prefix, p})
	return r
}

func (r *Router) Run(ctx context.Context, req Request) (*Result, error) {
	p, best := r.Default, -1
	for _, rt := range r.routes {
		if strings.HasPrefix(req.Model, rt.prefix) && len(rt.prefix) > best {
			p, best = rt.provider, len(rt.prefix)
		}
	}
	return p.Run(ctx, req)
}
