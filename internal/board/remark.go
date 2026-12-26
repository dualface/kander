package board

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
)

var Remark = func(_, text string) { _, _ = os.Stderr.WriteString(text) }

type remarkRoute struct {
	sink func(code, text string)
}

var (
	remarkMu     sync.RWMutex
	remarkRoutes = make(map[string][]*remarkRoute)
)

func RouteRemarks(root string, sink func(code, text string)) (release func()) {
	root = filepath.Clean(root)
	route := &remarkRoute{sink: sink}
	remarkMu.Lock()
	remarkRoutes[root] = append(remarkRoutes[root], route)
	remarkMu.Unlock()
	return func() {
		remarkMu.Lock()
		defer remarkMu.Unlock()
		routes := remarkRoutes[root]
		if i := slices.Index(routes, route); i >= 0 {
			routes = slices.Delete(routes, i, i+1)
			if len(routes) == 0 {
				delete(remarkRoutes, root)
			} else {
				remarkRoutes[root] = routes
			}
		}
	}
}

func EmitRemark(root, code, text string) {
	remark(root, code, text)
}

func remark(root, code, text string) {
	remarkMu.RLock()
	routes := remarkRoutes[filepath.Clean(root)]
	var route *remarkRoute
	if len(routes) > 0 {
		route = routes[len(routes)-1]
	}
	remarkMu.RUnlock()
	if route != nil {
		route.sink(code, text)
		return
	}
	Remark(code, text)
}
