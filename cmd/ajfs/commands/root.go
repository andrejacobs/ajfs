// Copyright (c) 2025 Andre Jacobs
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

// Package commands provide the subcommands for ajfs CLI.
package commands

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/go-aj/buildinfo"
	"github.com/andrejacobs/go-aj/stats"
	"github.com/spf13/cobra"
)

// rootCmd represents the base command when called without any subcommands.
var rootCmd = &cobra.Command{
	Use:     "ajfs",
	Version: buildinfo.VersionString(),
	Short:   "Andre Jacobs' file hierarchy snapshot tool.",
	Long: `Andre Jacobs' file hierarchy snapshot tool is used to save a file system
hierarchy to a single flat file database.

Which can then be used in an offline and independent way to do the following:
* Find duplicate files or entire duplicate subtrees.
* Compare differences between databases (snapshots) and or file systems.
* Find out which files would still need to be synced to another system.
* Search for entries that match certain criteria.
* List or export the entries to CSV, JSON or Hashdeep.
* Display the entries as a tree.

Exit codes:
  0  Success.
  1  An error occurred.
  2  Completed, but some files or directories could not be processed (for
     example unreadable paths that were skipped while scanning, or files
     that could not be hashed). The database is valid; use "ajfs resume"
     to retry the missing file signature hashes.
`,
}

// Main entry point for ajfs CLI.
func Execute() {
	os.Exit(run())
}

// run executes the root command and returns the process exit code.
//
//	0 = success
//	1 = error (config.ExitCodeError)
//	2 = completed, but some items could not be processed, e.g. unreadable
//	    files (config.ExitCodePartial)
//
// Commands may also return an *ExitCodeError to request a specific exit code,
// e.g. diff --exit-code.
func run() int {
	setupCommands()

	err := rootCmd.Execute()
	if err == nil {
		return 0
	}

	var exitErr *ExitCodeError
	if errors.As(err, &exitErr) {
		if exitErr.Err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", exitErr.Err)
		}
		return exitErr.Code
	}

	fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)

	if errors.Is(err, config.ErrPartial) {
		return config.ExitCodePartial
	}
	return config.ExitCodeError
}

// ExitCodeError makes the CLI exit with Code. Err is printed when it is not nil.
type ExitCodeError struct {
	Code int
	Err  error
}

func (e *ExitCodeError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit code %d", e.Code)
}

func (e *ExitCodeError) Unwrap() error {
	return e.Err
}

// Init cobra.
func init() {
	cobra.OnInitialize(initApp)
	cobra.OnFinalize(cleanupApplication)

	versionTemplate := `{{printf "%s: %s\n" .Name .Version}}`
	rootCmd.SetVersionTemplate(versionTemplate)

	// Persistent flags that are available to every subcommand
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Display verbose information.")

	// Errors are printed by run() (to stderr) and a usage dump on every
	// runtime error is just noise. Usage is still shown for flag errors.
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true
	rootCmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		cmd.PrintErrln(cmd.UsageString())
		return err
	})
}

// Run before any commands are run.
func initApp() {
	commonConfig.Init()
	commonConfig.Verbose = verbose

	if commonConfig.Verbose {
		startTime = time.Now()
	}
}

// Run after a command is finished.
func cleanupApplication() {
	if commonConfig.Verbose {
		commonConfig.VerbosePrintln("")
		stats.PrintTimeTaken(commonConfig.Stdout, "ajfs", startTime, time.Now())
	}
}

// Log error message to STDERR and exit the program with the specified exit code.

// Database path from the args.
func dbPathFromArgs(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return defaultDBPath
}

// Root cobra command.
func RootCmd() *cobra.Command {
	setupCommands()
	return rootCmd
}

// The help output groups the commands, in this order.
var commandGroups = []struct {
	ID       string
	Title    string
	Commands []string
}{
	{
		ID:       "creation",
		Title:    "Creation commands:",
		Commands: []string{"scan", "resume", "update", "fix"},
	},
	{
		ID:       "information",
		Title:    "Information commands:",
		Commands: []string{"info", "check", "list", "export", "tree", "search"},
	},
	{
		ID:       "comparison",
		Title:    "Comparison commands:",
		Commands: []string{"diff", "tosync", "dupes"},
	},
}

var setupOnce sync.Once

// setupCommands assigns the subcommands to their help groups (using cobra's
// built-in command groups) and orders them as listed in commandGroups.
func setupCommands() {
	setupOnce.Do(func() {
		cobra.EnableCommandSorting = false

		byName := make(map[string]*cobra.Command)
		for _, c := range rootCmd.Commands() {
			byName[c.Name()] = c
		}

		ordered := make([]*cobra.Command, 0, len(byName))
		for _, g := range commandGroups {
			rootCmd.AddGroup(&cobra.Group{ID: g.ID, Title: g.Title})
			for _, name := range g.Commands {
				c, ok := byName[name]
				if !ok {
					panic(fmt.Sprintf("command %q is listed in a help group but does not exist", name))
				}
				c.GroupID = g.ID
				ordered = append(ordered, c)
				delete(byName, name)
			}
		}

		if len(byName) > 0 {
			names := make([]string, 0, len(byName))
			for name := range byName {
				names = append(names, name)
			}
			panic(fmt.Sprintf("commands %v are not listed in a help group", names))
		}

		rootCmd.RemoveCommand(ordered...)
		rootCmd.AddCommand(ordered...)
	})
}

const (
	defaultDBPath = "./db.ajfs"
)

var (
	verbose      bool
	showProgress bool

	commonConfig config.CommonConfig

	startTime time.Time
)
