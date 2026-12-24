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
	"github.com/andrejacobs/ajfs/internal/app/list"
	"github.com/spf13/cobra"
)

// ajfs list.
var listCmd = &cobra.Command{
	Use:   "list",
	Short: "Display the database path entries.",
	Long:  `Display all the path entries stored inside a database.`,
	Example: `  # using the default ./db.ajfs database
  ajfs list

  # using a specific database
  ajfs list /path/to/database.ajfs

  # display full paths, file signature hashes and more information for each entry
  ajfs list --full --hash --more /path/to/database.ajfs`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg := list.Config{
			CommonConfig:     commonConfig,
			DisplayFullPaths: listDisplayFullPaths,
			DisplayHashes:    listDisplayHashes,
			DisplayMinimal:   !listDisplayMore,
		}
		cfg.DbPath = dbPathFromArgs(args)

		if err := list.Run(cfg); err != nil {
			return err
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(listCmd)

	listCmd.Flags().BoolVarP(&listDisplayFullPaths, "full", "f", false, "Display full paths for entries.")
	listCmd.Flags().BoolVarP(&listDisplayHashes, "hash", "s", false, "Display file signature hashes if available.")
	listCmd.Flags().BoolVarP(&listDisplayMore, "more", "m", false, "Display more information about the paths.")
}

var (
	listDisplayFullPaths bool
	listDisplayHashes    bool
	listDisplayMore      bool
)
