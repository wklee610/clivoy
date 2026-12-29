package modelcatalog

import (
	"context"
	"io"
	"os/exec"
	"regexp"
	"strings"
)

// agy models prints a table of slugs and display names. Match the padded
// columns only, so startup notices and sign-in instructions are not selectors.
var agyModelRow = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]*)(?:\t|  +)\s*(\S.*)$`)

func agyModels(ctx context.Context, cmd *exec.Cmd) ([]Model, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, discoveryError("agy")
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return nil, discoveryError("agy")
	}
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer stop()
	data, readErr := io.ReadAll(io.LimitReader(out, maxCatalogBytes+1))
	if readErr != nil || len(data) > maxCatalogBytes {
		_ = cmd.Cancel()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil || len(data) > maxCatalogBytes || err != nil {
		return nil, discoveryError("agy")
	}
	var models []Model
	for row := range strings.Lines(string(data)) {
		if fields := agyModelRow.FindStringSubmatch(strings.TrimSpace(row)); fields != nil {
			models = append(models, Model{ID: fields[1], Name: fields[2], Capabilities: []string{"chat"}})
		}
	}
	models = normalize(models)
	if len(models) == 0 {
		return nil, discoveryError("agy")
	}
	return models, nil
}
