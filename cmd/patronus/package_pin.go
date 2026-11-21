package main

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/darkquasar/patronus/internal/pinauthoring"
)

// newPackagePinCmd builds `pin <package>`, the Cobra adapter of the authoring
// pin resolver. It is not registered in root.go: the integration task mounts
// it under `patronus package pin`. The development runner (cmd/patronus-pin)
// delegates to the same pinauthoring.Run.
func newPackagePinCmd() *cobra.Command {
	return newPackagePinCmdWith(pinauthoring.Options{Token: os.Getenv("GITHUB_TOKEN")})
}

// newPackagePinCmdWith builds the command over a base Options (tests inject
// transport, clock and endpoints); flags fill the rest.
func newPackagePinCmdWith(base pinauthoring.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pin <package>",
		Short: "Resolve and record the placed-origin pins of one package manifest (authoring tool, uses the network)",
		Long: "Resolves the github pins of packages/<package>/patronus.yaml per declared platform\n" +
			"(publisher checksums, then release metadata digest, then a hash of the bytes) or takes the\n" +
			"patronus-origin pin from the build output, marks the set, and previews the manifest diff.\n" +
			"Nothing is written without --deploy. A failed resolution writes nothing.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := base
			opts.Package = args[0]
			return pinauthoring.Run(cmd.Context(), opts, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&base.CatalogRoot, "catalog-root", ".", "catalogue checkout holding packages/<name>/patronus.yaml")
	cmd.Flags().BoolVar(&base.Deploy, "deploy", false, "write the manifest (default: preview the diff and write nothing)")
	cmd.Flags().StringVar(&base.BuildOut, "build-out", "", "patronus build output tree for first-party kits (default <catalog-root>/registry)")
	cmd.Flags().StringVar(&base.BaseURL, "base-url", "", "published base URL for first-party kit tarballs (default: the official registry)")
	return cmd
}
