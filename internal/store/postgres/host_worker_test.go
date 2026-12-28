//go:build js

package postgres

import "github.com/yeomyeonggeori/blueclaw/internal/workerhost/workerhosttest"

func init() {
	workerhosttest.InstallNodeHost()
}
