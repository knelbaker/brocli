package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/chromedp/chromedp"
)

const accountsPerBrowser = 5

type browserGroup struct {
	root  context.Context
	close func()
	mode  string
	users int
}

type browserPool struct {
	mu         sync.Mutex
	devices    []string
	nextDevice int
	groups     map[*browserGroup]struct{}
	ui         *dashboard
	stats      sessionStats
}

// Only the blank root owns the process. Even the first pooled account gets
// a private context and window, so closing it cannot close its siblings.
func (p *browserPool) open(parent context.Context, mode string, opts []chromedp.ExecAllocatorOption, shared bool) (context.Context, func(), error) {
	if !shared {
		root, closeRoot, err := p.start(parent, opts)
		return root, closeRoot, err
	}
	group, err := p.reserve(parent, mode, opts)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := chromedp.NewContext(group.root, chromedp.WithNewBrowserContext(), chromedp.WithNewWindow(true))
	closeSession := func() {
		cancel()
		p.mu.Lock()
		group.users--
		last := group.users == 0
		if last {
			delete(p.groups, group)
		}
		p.mu.Unlock()
		if last {
			group.close()
		}
	}
	if err := chromedp.Do(ctx); err != nil {
		closeSession()
		return nil, nil, fmt.Errorf("cannot create isolated browser window: %w", err)
	}
	return ctx, closeSession, nil
}

func (p *browserPool) reserve(parent context.Context, mode string, opts []chromedp.ExecAllocatorOption) (*browserGroup, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for g := range p.groups {
		if g.mode == mode && g.users < accountsPerBrowser && g.root.Err() == nil {
			g.users++
			return g, nil
		}
	}
	device := p.preference(mode)
	if device != "" {
		// Prefer the device without hiding other adapters or software fallback.
		opts = append(opts[:len(opts):len(opts)], chromedp.Env("DRI_PRIME="+device))

	}
	root, closeRoot, err := p.start(parent, opts)
	if err != nil {
		return nil, err
	}
	if device != "" && p.ui == nil {
		fmt.Printf("Browser %d requested Vulkan GPU %s.\n", chromedp.FromContext(root).Browser.Process().Pid, device)
	}
	g := &browserGroup{root: root, close: closeRoot, mode: mode, users: 1}
	if p.groups == nil {
		p.groups = make(map[*browserGroup]struct{})
	}
	p.groups[g] = struct{}{}
	return g, nil
}

func (p *browserPool) start(parent context.Context, opts []chromedp.ExecAllocatorOption) (context.Context, func(), error) {
	alloc, release := chromedp.NewExecAllocator(parent, opts...)
	root, cancel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	if err := chromedp.Do(root); err != nil {
		cancel()
		release()
		return nil, nil, fmt.Errorf("cannot start Chrome or Chromium: %w", err)
	}
	p.stats.browsers.Add(1)
	return root, func() {
		cancel()
		release()
		p.stats.browsers.Add(-1)
	}, nil
}
