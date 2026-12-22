package cli

import (
	"context"
	"net/http"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	hw "github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

type App struct {
	cli.App
	HTTPClient *http.Client
}

var _ source.RevisionClient = (*hw.CloudClient)(nil)

func NewRoot(a *App) *cobra.Command {
	a.Provider = storage.Huawei
	a.Connect = a.connect
	a.WorkerEnv = "HUAWEIPHOTOS_METADATA_WORKERS"

	cmd := cli.NewRoot(&a.App)
	cmd.Short = "Search, compare and back up Huawei Photos libraries"
	cmd.AddCommand(a.cmdAuth())
	return cmd
}
func (a *App) connect(_ context.Context, dir string, _ bool) (cli.Connection, error) {
	sess, err := auth.Load(dir, a.Profile)
	if err != nil {
		return cli.Connection{}, err
	}
	client := hw.NewCloud(*sess, a.HTTPClient)
	return cli.Connection{Client: client, Account: auth.AccountHash(sess.AccountID), AfterClose: func() { a.persistSession(dir, *sess, client) }}, nil
}
