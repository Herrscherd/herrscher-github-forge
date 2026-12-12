package github

import (
	"testing"

	"github.com/Herrscherd/herrscher-contracts/i18n/i18ntest"
)

func TestTheCatalogHoldsEveryKeyInEveryLanguage(t *testing.T) {
	i18ntest.Check(t, localeRoot{})
}
