package api

import (
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/assert"
)

func TestNormalizeTenantSizeKeyUsesDeviceCanonicalSizes(t *testing.T) {
	assert.Equal(t, "4x6", normalizeTenantSizeKey("6"))
	assert.Equal(t, "4x6", normalizeTenantSizeKey("6in"))
	assert.Equal(t, "5x7", normalizeTenantSizeKey("7寸"))
	assert.Equal(t, "8x12", normalizeTenantSizeKey("12in"))
}

func TestTenantPriceBooksSupportMultipleCurrencies(t *testing.T) {
	priceBooks, err := sanitizeTenantSizePriceBooks(map[string]map[string]TenantCurrencyPriceRule{
		"6in": {
			"rmb": {
				Price: 6.5,
				DiscountRules: []TenantSizeDiscountRule{
					{MinQuantity: 3, DiscountRate: 0.9},
					{MinQuantity: 5, DiscountRate: 0.75},
				},
			},
			"usd": {
				Price: 1.25,
				DiscountRules: []TenantSizeDiscountRule{
					{MinQuantity: 1, DiscountRate: 1},
				},
			},
		},
	})

	assert.NoError(t, err)
	assert.Equal(t, 6.5, priceBooks["4x6"]["CNY"].Price)
	assert.Equal(t, 1.25, priceBooks["4x6"]["USD"].Price)
	if assert.Len(t, priceBooks["4x6"]["CNY"].DiscountRules, 3) {
		assert.Equal(t, 1, priceBooks["4x6"]["CNY"].DiscountRules[0].MinQuantity)
		assert.Equal(t, 1.0, priceBooks["4x6"]["CNY"].DiscountRules[0].DiscountRate)
		assert.Equal(t, 0.9, priceBooks["4x6"]["CNY"].DiscountRules[1].DiscountRate)
	}

	legacyPricing := legacyPricingFromPriceBooks(priceBooks)
	assert.Equal(t, 6.5, legacyPricing["4x6"])
	assert.Equal(t, []string{"CNY", "USD"}, supportedCurrenciesFromPriceBooks(priceBooks))
}

func TestTenantPricePlansSupportMultipleCurrencies(t *testing.T) {
	pricePlans, err := sanitizeTenantPricePlans(map[string]TenantPricePlan{
		"standard": {
			Note: "默认方案",
			Currencies: map[string]TenantCurrencyPriceRule{
				"CNY": {
					Price:    9,
					Rounding: &TenantPriceRoundingRule{Mode: "floor", Unit: 1},
					DiscountRules: []TenantSizeDiscountRule{
						{MinQuantity: 1, DiscountRate: 1},
						{MinQuantity: 3, DiscountRate: 0.92},
					},
				},
				"USD": {
					Price: 2,
					DiscountRules: []TenantSizeDiscountRule{
						{MinQuantity: 1, DiscountRate: 1},
					},
				},
			},
		},
	})
	assert.NoError(t, err)

	rawPricePlans, err := marshalTenantPricePlans(pricePlans)
	assert.NoError(t, err)

	loaded, err := tenantPricePlansMap(models.Tenant{PricePlans: rawPricePlans})
	assert.NoError(t, err)
	assert.Equal(t, "默认方案", loaded["standard"].Note)
	assert.Equal(t, 9.0, loaded["standard"].Currencies["CNY"].Price)
	assert.Equal(t, "floor", loaded["standard"].Currencies["CNY"].Rounding.Mode)
	assert.Equal(t, 1.0, loaded["standard"].Currencies["CNY"].Rounding.Unit)
	assert.Equal(t, 2.0, loaded["standard"].Currencies["USD"].Price)
	assert.Nil(t, loaded["standard"].Currencies["USD"].Rounding)
	assert.Equal(t, []string{"CNY", "USD"}, supportedCurrenciesFromPricePlans(loaded))
	assert.Equal(t, 9.0, pricingFromPricePlans(loaded)["standard"])
}
