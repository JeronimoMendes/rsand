package docker

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func directorySize(ctx context.Context, dir string) (int64, error) {
	out, err := exec.CommandContext(ctx, "du", "-sbx", "--", dir).CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("size data: %w: %s", err, out)
	}
	bytes, _, _ := strings.Cut(string(out), "\t")
	return strconv.ParseInt(bytes, 10, 64)
}
