package e2e

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
)

var _ = Describe("Healthz API", func() {
	It("返回ok状态", func() {
		body := newExpect().GET(`/healthz`).
			Expect().
			Status(http.StatusOK).
			JSON().Object()

		body.Value("status").String().IsEqual("ok")
	})
})
