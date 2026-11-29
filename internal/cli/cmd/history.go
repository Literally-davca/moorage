package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"moorage/internal/cli/client"
	"moorage/internal/engine"
)

func newHistoryCmd(opts *rootOpts) *cobra.Command {
	root := &cobra.Command{
		Use:     "history",
		Aliases: []string{"hist"},
		Short:   "Inspect git revision history, diff, and rollback stacks",
	}

	root.AddCommand(
		&cobra.Command{
			Use:               "list <stack>",
			Aliases:           []string{"ls"},
			Short:             "List saved git revisions of a stack",
			Args:              cobra.ExactArgs(1),
			ValidArgsFunction: completeStacks(opts, 1),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				c, hostID, err := opts.connect(ctx)
				if err != nil {
					return err
				}
				var list []client.Version
				if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/stacks/"+url.PathEscape(args[0])+"/history", &list); err != nil {
					return err
				}
				if opts.jsonOut {
					return printJSON(cmd.OutOrStdout(), list)
				}
				if opts.quiet {
					for _, v := range list {
						fmt.Fprintln(cmd.OutOrStdout(), v.Hash)
					}
					return nil
				}
				tw := newTab(cmd.OutOrStdout())
				fmt.Fprintln(tw, "HASH\tDATE\tAUTHOR\tMESSAGE")
				for _, v := range list {
					short := v.Short
					if short == "" && len(v.Hash) >= 7 {
						short = v.Hash[:7]
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", short, v.At.Local().Format("2006-01-02 15:04"), v.Author, v.Message)
				}
				return tw.Flush()
			},
		},
		&cobra.Command{
			Use:               "show <stack> <hash>",
			Short:             "Print the files (compose.yaml, .env) of a revision",
			Args:              cobra.ExactArgs(2),
			ValidArgsFunction: completeStackAndVersions(opts, 2),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				c, hostID, err := opts.connect(ctx)
				if err != nil {
					return err
				}
				v, err := fetchVersion(ctx, c, hostID, args[0], args[1])
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return printJSON(cmd.OutOrStdout(), v)
				}
				if v.Content == nil {
					return errNoContent
				}
				for _, name := range sortedKeys(v.Content) {
					fmt.Fprintf(cmd.OutOrStdout(), "# %s\n%s", name, v.Content[name])
					if !strings.HasSuffix(v.Content[name], "\n") {
						fmt.Fprintln(cmd.OutOrStdout())
					}
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "diff <stack> <hash> [hash|live]",
			Short: "Show what a revision changed, or compare it with another revision or the live files",
			Long: "With one hash, prints what that revision changed against the previous one.\n" +
				"With a second hash, compares the two revisions; with \"live\", compares the revision with the files on disk now.",
			Args:              cobra.RangeArgs(2, 3),
			ValidArgsFunction: completeStackAndVersions(opts, 3),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				c, hostID, err := opts.connect(ctx)
				if err != nil {
					return err
				}
				a, err := fetchVersion(ctx, c, hostID, args[0], args[1])
				if err != nil {
					return err
				}
				var diff string
				if len(args) == 2 {
					diff = engine.FormatFileDiffs(a.Diff)
				} else {
					if a.Content == nil {
						return errNoContent
					}
					var b map[string]string
					if args[2] == "live" {
						var st client.Stack
						if err := c.Get(ctx, fmt.Sprintf("/api/hosts/%s/stacks/%s",
							url.PathEscape(hostID), url.PathEscape(args[0])), &st); err != nil {
							return err
						}
						b = map[string]string{}
						if st.Compose != "" {
							b["compose.yaml"] = st.Compose
						}
						if st.Env != "" {
							b[".env"] = st.Env
						}
					} else {
						bv, err := fetchVersion(ctx, c, hostID, args[0], args[2])
						if err != nil {
							return err
						}
						if bv.Content == nil {
							return errNoContent
						}
						b = bv.Content
					}
					diff = contentDiff(a.Content, b)
				}
				if opts.jsonOut {
					return printJSON(cmd.OutOrStdout(), map[string]string{"diff": diff})
				}
				if diff == "" {
					diff = "No differences.\n"
				}
				fmt.Fprint(cmd.OutOrStdout(), diff)
				return nil
			},
		},
		newRollbackCmd(opts),
	)

	return root
}

func newRollbackCmd(opts *rootOpts) *cobra.Command {
	var deploy bool
	cmd := &cobra.Command{
		Use:               "rollback <stack> <hash>",
		Short:             "Restore stack files from a git revision (and optionally deploy)",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeStackAndVersions(opts, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ok, err := opts.confirm(cmd, fmt.Sprintf("Rollback stack %q to revision %s?", args[0], args[1]))
			if err != nil || !ok {
				return err
			}
			ctx := cmd.Context()
			c, hostID, err := opts.connect(ctx)
			if err != nil {
				return err
			}
			hash, err := resolveHash(ctx, c, hostID, args[0], args[1])
			if err != nil {
				return err
			}
			var resp map[string]any
			if err := c.Post(ctx, fmt.Sprintf("/api/hosts/%s/stacks/%s/restore",
				url.PathEscape(hostID), url.PathEscape(args[0])), map[string]any{
				"hash":   hash,
				"deploy": deploy,
			}, &resp); err != nil {
				return err
			}
			if opts.jsonOut {
				return printJSON(cmd.OutOrStdout(), resp)
			}
			if !opts.quiet {
				fmt.Fprintf(cmd.OutOrStdout(), "Rolled back %s to %s (deployed=%v).\n", args[0], args[1], deploy)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&deploy, "deploy", true, "deploy immediately after restoring files")
	return cmd
}

func newRestoreCmd(opts *rootOpts) *cobra.Command {
	root := &cobra.Command{
		Use:   "restore",
		Short: "List or restore previously deleted stacks",
	}

	root.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List deleted stacks recoverable from git history",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, hostID, err := opts.connect(ctx)
			if err != nil {
				return err
			}
			var del []client.DeletedStack
			if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/deleted-stacks", &del); err != nil {
				return err
			}
			if opts.jsonOut {
				return printJSON(cmd.OutOrStdout(), del)
			}
			tw := newTab(cmd.OutOrStdout())
			fmt.Fprintln(tw, "STACK\tHASH\tDELETED AT\tAUTHOR")
			for _, d := range del {
				short := d.Hash
				if len(short) > 7 {
					short = short[:7]
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", d.Name, short, d.At.Local().Format("2006-01-02 15:04"), d.Author)
			}
			return tw.Flush()
		},
	})

	var deploy bool
	applyCmd := &cobra.Command{
		Use:               "stack <name> <hash>",
		Short:             "Restore a deleted stack by name and git commit hash",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeDeletedStackAndVersions(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, hostID, err := opts.connect(ctx)
			if err != nil {
				return err
			}
			var resp map[string]any
			if err := c.Post(ctx, fmt.Sprintf("/api/hosts/%s/deleted-stacks/%s/restore",
				url.PathEscape(hostID), url.PathEscape(args[0])), map[string]any{
				"hash":   args[1],
				"deploy": deploy,
			}, &resp); err != nil {
				return err
			}
			if opts.jsonOut {
				return printJSON(cmd.OutOrStdout(), resp)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Restored stack %s (deploy=%v).\n", args[0], deploy)
			return nil
		},
	}
	applyCmd.Flags().BoolVar(&deploy, "deploy", false, "also deploy immediately after restore")
	root.AddCommand(applyCmd)

	return root
}

var errNoContent = errors.New("this host's agent is too old to send revision files; update the agent")

// resolveHash turns a short hash (as completion and `history list` print it) into the full one the API needs.
func resolveHash(ctx context.Context, c *client.Client, hostID, stack, ref string) (string, error) {
	if len(ref) == 40 {
		return ref, nil
	}
	var list []client.Version
	if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/stacks/"+url.PathEscape(stack)+"/history", &list); err != nil {
		return "", err
	}
	var found []string
	for _, v := range list {
		if ref != "" && strings.HasPrefix(v.Hash, ref) {
			found = append(found, v.Hash)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("no revision %q in the history of %s", ref, stack)
	default:
		return "", fmt.Errorf("revision %q is ambiguous, use more characters", ref)
	}
}

// fetchVersion loads one revision with its diff and file contents.
func fetchVersion(ctx context.Context, c *client.Client, hostID, stack, ref string) (client.Version, error) {
	var v client.Version
	hash, err := resolveHash(ctx, c, hostID, stack, ref)
	if err != nil {
		return v, err
	}
	err = c.Get(ctx, fmt.Sprintf("/api/hosts/%s/stacks/%s/history/%s",
		url.PathEscape(hostID), url.PathEscape(stack), url.PathEscape(hash)), &v)
	return v, err
}

// contentDiff compares two sets of stack files (name -> text), file by file.
func contentDiff(a, b map[string]string) string {
	names := map[string]string{}
	for n := range a {
		names[n] = ""
	}
	for n := range b {
		names[n] = ""
	}
	var out strings.Builder
	for _, n := range sortedKeys(names) {
		if d := engine.UnifiedDiff(a[n], b[n], 3); d != "" {
			out.WriteString("--- " + n + "\n" + d)
		}
	}
	return out.String()
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
