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

package commands

import (
	"github.com/andrejacobs/ajfs/internal/app/update"
	"github.com/spf13/cobra"
)

// ajfs update.
var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Perform a new scan and update an existing database.",
	Long: `Perform a new scan on the root path and update an existing database.

The file system hierarchy specified by the root path stored in the database
will be scanned again and effectively a new updated database will be created.

However the strength in this command comes into play if the database also
contains the calculated file signature hashes. In this case the previously
calculated signatures will be copied as is for existing entries and only new
file entries will be calculated.

A backup of the existing database will first be created (with .bak suffix)
and if any error occurred then the database will be restored.
`,
	Example: `  # update the existing default ./db.ajfs database
  ajfs update

  # update the specific database and show a progress bar
  ajfs update --progress /path/to/database.ajfs`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		filterCfg, err := parseFilterConfig()
		if err != nil {
			return err
		}

		commonConfig.Progress = showProgress

		cfg := update.Config{
			CommonConfig: commonConfig,
			FilterConfig: *filterCfg,
			KeepCopyPath: keepCopyPath,
			Strict:       updateStrict,
		}
		cfg.DbPath = dbPathFromArgs(args)

		if err := update.Run(cfg); err != nil {
			return err
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(updateCmd)

	updateCmd.Flags().BoolVarP(&showProgress, "progress", "p", false, "Display progress information.")
	updateCmd.Flags().StringVarP(&keepCopyPath, "keep-copy", "k", "", "Path to where to keep a copy of the existing database before the update.")
	updateCmd.Flags().BoolVar(&updateStrict, "strict", false, "Fail on the first file or directory that can't be read, instead of skipping it.")

	addPathFilteringFlags(updateCmd)
}

var (
	keepCopyPath string
	updateStrict bool
)
