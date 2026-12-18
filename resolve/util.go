package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"roblox-cli/resolve/helpers"
)

func main() {
	var r helpers.Resolver
	user := flag.Bool("user", false, "resolve a player's current server")
	flag.StringVar(&r.TokenFile, "token", "", "session file (default ~/.config/brocli/account.token)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: resolve [--token FILE] PLACE_ID [VIP_LINK]\n       resolve [--token FILE] --user USER_ID")
	}
	flag.Parse()
	ctx := context.Background()
	var link string
	var err error
	switch {
	case *user && flag.NArg() == 1:
		link, err = r.User(ctx, flag.Arg(0))
	case !*user && (flag.NArg() == 1 || flag.NArg() == 2):
		if flag.NArg() == 2 && flag.Arg(1) == "" {
			err = errors.New("empty VIP link")
		} else {
			link, err = r.Game(ctx, flag.Arg(0), flag.Arg(1))
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "resolve:", err)
		os.Exit(1)
	}
	fmt.Println(link)
}
