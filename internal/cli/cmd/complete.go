package cmd

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"moorage/internal/cli/client"
)

const completeTimeout = 2 * time.Second

func completionCtx(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	base := context.Background()
	if cmd != nil && cmd.Context() != nil {
		base = cmd.Context()
	}
	return context.WithTimeout(base, completeTimeout)
}

func completeStacks(opts *rootOpts, maxArgs int) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= maxArgs {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, hostID, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return fetchStackCompletions(ctx, c, hostID, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func completeStacksFlag(opts *rootOpts) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, hostID, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return fetchStackCompletions(ctx, c, hostID, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func fetchStackCompletions(ctx context.Context, c *client.Client, hostID, prefix string) []string {
	var res struct {
		Stacks []client.StackSummary `json:"stacks"`
	}
	if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/stacks", &res); err != nil {
		return nil
	}
	var out []string
	for _, s := range res.Stacks {
		if prefix != "" && !strings.HasPrefix(s.Name, prefix) {
			continue
		}
		desc := s.Status
		if s.DisplayName != "" && s.DisplayName != s.Name {
			desc = s.DisplayName + " (" + s.Status + ")"
		}
		out = append(out, s.Name+"\t"+desc)
	}
	return out
}

func completeHosts(opts *rootOpts, maxArgs int) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if maxArgs > 0 && len(args) >= maxArgs {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, err := opts.client()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		hosts, err := c.Hosts(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, h := range hosts {
			if toComplete != "" && !strings.HasPrefix(h.ID, toComplete) {
				continue
			}
			state := "offline"
			if h.Connected {
				state = "online"
			}
			out = append(out, fmt.Sprintf("%s\t%s (%s)", h.ID, h.Name, state))
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeStackAndVersions(opts *rootOpts, maxArgs int) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return completeStacks(opts, 1)(cmd, args, toComplete)
		}
		if len(args) >= maxArgs {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, hostID, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var list []client.Version
		if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/stacks/"+url.PathEscape(args[0])+"/history", &list); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, v := range list {
			h := v.Short
			if h == "" {
				h = v.Hash
			}
			if toComplete != "" && !strings.HasPrefix(h, toComplete) && !strings.HasPrefix(v.Hash, toComplete) {
				continue
			}
			out = append(out, fmt.Sprintf("%s\t%s", h, v.Message))
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeDeletedStackAndVersions(opts *rootOpts) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= 2 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, hostID, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var del []client.DeletedStack
		if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/deleted-stacks", &del); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		if len(args) == 0 {
			seen := map[string]bool{}
			for _, d := range del {
				if seen[d.Name] || (toComplete != "" && !strings.HasPrefix(d.Name, toComplete)) {
					continue
				}
				seen[d.Name] = true
				out = append(out, d.Name+"\tdeleted "+d.At.Local().Format("2006-01-02"))
			}
			return out, cobra.ShellCompDirectiveNoFileComp
		}
		for _, d := range del {
			if d.Name != args[0] {
				continue
			}
			h := d.Hash
			if len(h) > 7 {
				h = h[:7]
			}
			if toComplete != "" && !strings.HasPrefix(h, toComplete) && !strings.HasPrefix(d.Hash, toComplete) {
				continue
			}
			out = append(out, h+"\t"+d.Author)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeChecks(opts *rootOpts) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, _, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var list []client.Check
		if err := c.Get(ctx, "/api/checks", &list); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, ch := range list {
			idStr := fmt.Sprintf("%d", ch.ID)
			if toComplete != "" && !strings.HasPrefix(idStr, toComplete) {
				continue
			}
			out = append(out, idStr+"\t"+ch.Name)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeMaintenance(opts *rootOpts) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, _, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var list []client.MaintenanceWindow
		if err := c.Get(ctx, "/api/maintenance", &list); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, m := range list {
			idStr := fmt.Sprintf("%d", m.ID)
			if toComplete != "" && !strings.HasPrefix(idStr, toComplete) {
				continue
			}
			out = append(out, idStr+"\t"+m.Title)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeTokens(opts *rootOpts) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, err := opts.client()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var res struct {
			Tokens []client.APIToken `json:"tokens"`
		}
		if err := c.Get(ctx, "/api/tokens", &res); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, t := range res.Tokens {
			idStr := fmt.Sprintf("%d", t.ID)
			if toComplete != "" && !strings.HasPrefix(idStr, toComplete) {
				continue
			}
			out = append(out, idStr+"\t"+t.Name)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeTemplates(opts *rootOpts) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := completionCtx(cmd)
		defer cancel()
		c, _, err := opts.connect(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var cat client.TemplateCatalog
		if err := c.Get(ctx, "/api/templates", &cat); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, t := range cat.Templates {
			ref := t.Source + "/" + t.ID
			if toComplete != "" && !strings.HasPrefix(ref, toComplete) {
				continue
			}
			out = append(out, ref+"\t"+t.Name)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}
