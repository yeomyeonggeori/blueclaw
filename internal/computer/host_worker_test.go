//go:build js

package computer

import "github.com/yeomyeonggeori/blueclaw/internal/workerhost/workerhosttest"

func init() {
	workerhosttest.InstallNodeHost()
}
