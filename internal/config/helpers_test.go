// SPDX-License-Identifier: Elastic-2.0

package config_test

import "os"

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o600) }
