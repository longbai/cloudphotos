package cli

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestMetadataWorkers(t *testing.T) {
	for _, args := range [][]string{{"auth", "login"}, {"scan"}} {
		for _, tc := range []struct {
			env, flag string
			want      int
		}{
			{"", "", 2}, {"1", "", 1}, {"3", "2", 2}, {"bad", "2", 2}, {"13", "", 0}, {"", "0", 0}, {"bad", "", 0},
		} {
			t.Setenv("HUAWEIPHOTOS_METADATA_WORKERS", tc.env)
			root := NewRoot(&App{})
			cmd, _, err := root.Find(args)
			if err != nil {
				t.Fatal(err)
			}
			got := 0
			cmd.RunE = func(c *cobra.Command, _ []string) error { got, _ = c.Flags().GetInt("metadata-workers"); return nil }
			argv := append([]string{}, args...)
			if tc.flag != "" {
				argv = append(argv, "--metadata-workers", tc.flag)
			}
			root.SetArgs(argv)
			err = root.Execute()
			if (err != nil) != (tc.want == 0) || got != tc.want {
				t.Fatalf("%v %+v got %d err %v", args, tc, got, err)
			}
		}
	}
}
