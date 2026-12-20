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
func (p *browserPool) open(parent, accountCtx context.Context, mode string, opts []chromedp.ExecAllocatorOption, shared bool) (context.Context, func(), error) {
	if !shared {
		root, closeRoot, err := p.start(accountCtx, opts)
		return root, closeRoot, err
	}
	group, err := p.reserve(parent, accountCtx, mode, opts)
	if err != nil {
		return nil, nil, err
	}
	// The pool lifetime owns the process. Account cancellation only tears
	// down this window, even when this account created the group.
	window, stopWindow := context.WithCancel(group.root)
	unlink := context.AfterFunc(accountCtx, stopWindow)
	ctx, cancel := chromedp.NewContext(window, chromedp.WithNewBrowserContext(), chromedp.WithNewWindow(true))
	closeSession := func() {
		unlink()
		stopWindow()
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

func (p *browserPool) reserve(parent, accountCtx context.Context, mode string, opts []chromedp.ExecAllocatorOption) (*browserGroup, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := accountCtx.Err(); err != nil {
		return nil, err
	}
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
	// Before publication this group has no siblings. Let the initiating
	// account cancel startup, then detach it before making the group reusable.
	lifetime, release := context.WithCancel(parent)
	detach := context.AfterFunc(accountCtx, release)
	root, closeRoot, err := p.start(lifetime, opts)
	detached := detach()
	if err != nil {
		release()
		return nil, err
	}
	if !detached {
		release()
		closeRoot()
		return nil, accountCtx.Err()
	}
	if device != "" && p.ui == nil {
		fmt.Printf("Browser %d requested Vulkan GPU %s.\n", chromedp.FromContext(root).Browser.Process().Pid, device)
	}
	g := &browserGroup{root: root, close: func() { release(); closeRoot() }, mode: mode, users: 1}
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
