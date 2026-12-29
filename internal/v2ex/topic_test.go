// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package v2ex

import "testing"

func TestTopicID(t *testing.T) {
	for _, s := range []string{" https://www.v2ex.com/t/123#reply40 ", "http://V2EX.com/t/123/?p=2", "edge.v2ex.com/t/123"} {
		if id, ok := TopicID(s); !ok || id != 123 {
			t.Errorf("rejected %s", s)
		}
	}
	for _, s := range []string{"https://fakev2ex.com/t/1", "https://v2ex.com@localhost/t/2", "https://u@v2ex.com/t/5", "ftp://v2ex.com/t/1", "v2ex.com:80/t/1", "v2ex.com/t/1/extra", "v2ex.com/t/0", "v2ex.com/t/-2", "v2ex.com/t/999999999999999999999999", "/t/1"} {
		if _, ok := TopicID(s); ok {
			t.Errorf("accepted %s", s)
		}
	}
}
