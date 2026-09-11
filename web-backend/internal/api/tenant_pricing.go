package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

var errUnsupportedPrintSize = errors.New("unsupported print size")

var defaultTenantSizePricing = map[string]float64{
	"4x6":  5,
	"5x7":  5,
	"6x8":  5,
	"8x12": 5,
}

const defaultTenantPricingCurrency = "CNY"

type TenantSizeDiscountRule struct {
	MinQuantity  int     `json:"min_quantity"`
	DiscountRate float64 `json:"discount_rate"`
}

type TenantCurrencyPriceRule struct {
	Price         float64                  `json:"price"`
	DiscountRules []TenantSizeDiscountRule `json:"discount_rules"`
	Rounding      *TenantPriceRoundingRule `json:"rounding,omitempty"`
}

type TenantPriceRoundingRule struct {
	Mode string  `json:"mode"`
	Unit float64 `json:"unit,omitempty"`
}

type TenantPricePlan struct {
	Note       string                             `json:"note,omitempty"`
	Currencies map[string]TenantCurrencyPriceRule `json:"currencies"`
}

var defaultTenantSizeDiscountRules = map[string][]TenantSizeDiscountRule{
	"4x6": {
		{MinQuantity: 1, DiscountRate: 1},
		{MinQuantity: 3, DiscountRate: 0.95},
		{MinQuantity: 5, DiscountRate: 0.8},
	},
	"5x7": {
		{MinQuantity: 1, DiscountRate: 1},
		{MinQuantity: 3, DiscountRate: 0.95},
		{MinQuantity: 5, DiscountRate: 0.8},
	},
	"6x8": {
		{MinQuantity: 1, DiscountRate: 1},
		{MinQuantity: 3, DiscountRate: 0.95},
		{MinQuantity: 5, DiscountRate: 0.8},
	},
	"8x12": {
		{MinQuantity: 1, DiscountRate: 1},
		{MinQuantity: 3, DiscountRate: 0.95},
		{MinQuantity: 5, DiscountRate: 0.8},
	},
}

func cloneDefaultTenantSizePricing() map[string]float64 {
	cloned := make(map[string]float64, len(defaultTenantSizePricing))
	for size, price := range defaultTenantSizePricing {
		cloned[size] = price
	}
	return cloned
}

func cloneDefaultTenantSizeDiscountRules() map[string][]TenantSizeDiscountRule {
	cloned := make(map[string][]TenantSizeDiscountRule, len(defaultTenantSizeDiscountRules))
	for size, rules := range defaultTenantSizeDiscountRules {
		copied := make([]TenantSizeDiscountRule, len(rules))
		copy(copied, rules)
		cloned[size] = copied
	}
	return cloned
}

func cloneDefaultTenantSizePriceBooks() map[string]map[string]TenantCurrencyPriceRule {
	priceBooks := make(map[string]map[string]TenantCurrencyPriceRule, len(defaultTenantSizePricing))
	for size, price := range defaultTenantSizePricing {
		rules := defaultTenantSizeDiscountRules[size]
		copiedRules := make([]TenantSizeDiscountRule, len(rules))
		copy(copiedRules, rules)
		priceBooks[size] = map[string]TenantCurrencyPriceRule{
			defaultTenantPricingCurrency: {
				Price:         price,
				DiscountRules: copiedRules,
			},
		}
	}
	return priceBooks
}

func cloneDefaultTenantPricePlans() map[string]TenantPricePlan {
	return map[string]TenantPricePlan{
		"standard": {
			Note: "默认方案",
			Currencies: map[string]TenantCurrencyPriceRule{
				"CNY": {
					Price: 5,
					DiscountRules: []TenantSizeDiscountRule{
						{MinQuantity: 1, DiscountRate: 1},
						{MinQuantity: 3, DiscountRate: 0.95},
						{MinQuantity: 5, DiscountRate: 0.8},
					},
				},
				"USD": {
					Price: 1,
					DiscountRules: []TenantSizeDiscountRule{
						{MinQuantity: 1, DiscountRate: 1},
						{MinQuantity: 3, DiscountRate: 0.95},
						{MinQuantity: 5, DiscountRate: 0.8},
					},
				},
			},
		},
	}
}

func normalizeTenantSizeKey(size string) string {
	normalized := strings.ToLower(strings.TrimSpace(size))
	normalized = strings.ReplaceAll(normalized, " ", "")
	normalized = strings.ReplaceAll(normalized, "*", "x")
	normalized = strings.ReplaceAll(normalized, "×", "x")
	switch normalized {
	case "6", "6寸", "6寸照片", "6in", "6inch", "6英寸", "4x6":
		return "4x6"
	case "7", "7寸", "7寸照片", "7in", "7inch", "7英寸", "5x7":
		return "5x7"
	case "8", "8寸", "8in", "8inch", "8英寸", "6x8":
		return "6x8"
	case "10", "10寸", "10in", "10inch", "10英寸", "8x10":
		return "8x10"
	case "12", "12寸", "12in", "12inch", "12英寸", "8x12":
		return "8x12"
	default:
		return normalized
	}
}

func normalizeTenantCurrency(currency string) string {
	normalized := strings.ToUpper(strings.TrimSpace(currency))
	switch normalized {
	case "", "RMB", "CNH", "YUAN":
		return "CNY"
	default:
		return normalized
	}
}

func sanitizeTenantPriceRounding(plan, currency string, rounding *TenantPriceRoundingRule) (*TenantPriceRoundingRule, error) {
	if rounding == nil {
		return nil, nil
	}
	mode := strings.ToLower(strings.TrimSpace(rounding.Mode))
	switch mode {
	case "", "none":
		return nil, nil
	case "floor":
		unit := rounding.Unit
		if unit == 0 {
			unit = 1
		}
		if math.IsNaN(unit) || math.IsInf(unit, 0) || unit <= 0 {
			return nil, fmt.Errorf("price_plans for %s/%s rounding unit must be greater than 0", plan, currency)
		}
		return &TenantPriceRoundingRule{Mode: "floor", Unit: unit}, nil
	default:
		return nil, fmt.Errorf("price_plans for %s/%s contains unsupported rounding mode", plan, currency)
	}
}

func sanitizeTenantDiscountRuleList(size string, rules []TenantSizeDiscountRule) ([]TenantSizeDiscountRule, error) {
	ruleByQuantity := make(map[int]TenantSizeDiscountRule, len(rules)+1)
	for _, rule := range rules {
		if rule.MinQuantity < 1 {
			return nil, fmt.Errorf("size_discount_rules for %s must use min_quantity >= 1", size)
		}
		if math.IsNaN(rule.DiscountRate) || math.IsInf(rule.DiscountRate, 0) || rule.DiscountRate <= 0 || rule.DiscountRate > 1 {
			return nil, fmt.Errorf("size_discount_rules for %s must use discount_rate between 0 and 1", size)
		}
		ruleByQuantity[rule.MinQuantity] = TenantSizeDiscountRule{
			MinQuantity:  rule.MinQuantity,
			DiscountRate: rule.DiscountRate,
		}
	}
	if _, ok := ruleByQuantity[1]; !ok {
		ruleByQuantity[1] = TenantSizeDiscountRule{MinQuantity: 1, DiscountRate: 1}
	}

	quantities := make([]int, 0, len(ruleByQuantity))
	for quantity := range ruleByQuantity {
		quantities = append(quantities, quantity)
	}
	sort.Ints(quantities)

	sortedRules := make([]TenantSizeDiscountRule, 0, len(quantities))
	for _, quantity := range quantities {
		sortedRules = append(sortedRules, ruleByQuantity[quantity])
	}
	return sortedRules, nil
}

func sanitizeTenantSizePricing(input map[string]float64) (map[string]float64, error) {
	if len(input) == 0 {
		return nil, errors.New("size_pricing must include at least one size")
	}

	sanitized := make(map[string]float64, len(input))
	for size, price := range input {
		normalizedSize := normalizeTenantSizeKey(size)
		if normalizedSize == "" {
			return nil, errors.New("size_pricing contains an empty size")
		}
		if math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 {
			return nil, fmt.Errorf("size_pricing for %s must be greater than 0", normalizedSize)
		}
		sanitized[normalizedSize] = price
	}
	return sanitized, nil
}

func sanitizeTenantSizeDiscountRules(input map[string][]TenantSizeDiscountRule) (map[string][]TenantSizeDiscountRule, error) {
	if len(input) == 0 {
		return nil, errors.New("size_discount_rules must include at least one size")
	}

	sanitized := make(map[string][]TenantSizeDiscountRule, len(input))
	for size, rules := range input {
		normalizedSize := normalizeTenantSizeKey(size)
		if normalizedSize == "" {
			return nil, errors.New("size_discount_rules contains an empty size")
		}

		sortedRules, err := sanitizeTenantDiscountRuleList(normalizedSize, rules)
		if err != nil {
			return nil, err
		}
		sanitized[normalizedSize] = sortedRules
	}

	return sanitized, nil
}

func sanitizeTenantSizePriceBooks(input map[string]map[string]TenantCurrencyPriceRule) (map[string]map[string]TenantCurrencyPriceRule, error) {
	if len(input) == 0 {
		return nil, errors.New("size_price_books must include at least one size")
	}

	sanitized := make(map[string]map[string]TenantCurrencyPriceRule, len(input))
	for size, pricesByCurrency := range input {
		normalizedSize := normalizeTenantSizeKey(size)
		if normalizedSize == "" {
			return nil, errors.New("size_price_books contains an empty size")
		}
		if len(pricesByCurrency) == 0 {
			return nil, fmt.Errorf("size_price_books for %s must include at least one currency", normalizedSize)
		}
		sanitizedPrices := make(map[string]TenantCurrencyPriceRule, len(pricesByCurrency))
		for currency, priceRule := range pricesByCurrency {
			normalizedCurrency := normalizeTenantCurrency(currency)
			if normalizedCurrency == "" {
				return nil, fmt.Errorf("size_price_books for %s contains an empty currency", normalizedSize)
			}
			if math.IsNaN(priceRule.Price) || math.IsInf(priceRule.Price, 0) || priceRule.Price <= 0 {
				return nil, fmt.Errorf("size_price_books for %s/%s must use price greater than 0", normalizedSize, normalizedCurrency)
			}
			rules, err := sanitizeTenantDiscountRuleList(normalizedSize, priceRule.DiscountRules)
			if err != nil {
				return nil, err
			}
			sanitizedPrices[normalizedCurrency] = TenantCurrencyPriceRule{
				Price:         priceRule.Price,
				DiscountRules: rules,
			}
		}
		sanitized[normalizedSize] = sanitizedPrices
	}
	return sanitized, nil
}

func sanitizeTenantPricePlans(input map[string]TenantPricePlan) (map[string]TenantPricePlan, error) {
	if len(input) == 0 {
		return nil, errors.New("price_plans must include at least one plan")
	}

	sanitized := make(map[string]TenantPricePlan, len(input))
	for plan, pricePlan := range input {
		normalizedPlan := strings.TrimSpace(plan)
		if normalizedPlan == "" {
			return nil, errors.New("price_plans contains an empty plan")
		}
		if len(pricePlan.Currencies) == 0 {
			return nil, fmt.Errorf("price_plans for %s must include at least one currency", normalizedPlan)
		}
		sanitizedCurrencies := make(map[string]TenantCurrencyPriceRule, len(pricePlan.Currencies))
		for currency, priceRule := range pricePlan.Currencies {
			normalizedCurrency := normalizeTenantCurrency(currency)
			if normalizedCurrency == "" {
				return nil, fmt.Errorf("price_plans for %s contains an empty currency", normalizedPlan)
			}
			if math.IsNaN(priceRule.Price) || math.IsInf(priceRule.Price, 0) || priceRule.Price <= 0 {
				return nil, fmt.Errorf("price_plans for %s/%s must use price greater than 0", normalizedPlan, normalizedCurrency)
			}
			rules, err := sanitizeTenantDiscountRuleList(normalizedPlan, priceRule.DiscountRules)
			if err != nil {
				return nil, err
			}
			rounding, err := sanitizeTenantPriceRounding(normalizedPlan, normalizedCurrency, priceRule.Rounding)
			if err != nil {
				return nil, err
			}
			sanitizedCurrencies[normalizedCurrency] = TenantCurrencyPriceRule{
				Price:         priceRule.Price,
				DiscountRules: rules,
				Rounding:      rounding,
			}
		}
		sanitized[normalizedPlan] = TenantPricePlan{
			Note:       strings.TrimSpace(pricePlan.Note),
			Currencies: sanitizedCurrencies,
		}
	}
	return sanitized, nil
}

func marshalTenantSizePricing(pricing map[string]float64) (datatypes.JSON, error) {
	sanitized, err := sanitizeTenantSizePricing(pricing)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(sanitized)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(raw), nil
}

func tenantSizePricingMap(raw datatypes.JSON) (map[string]float64, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return cloneDefaultTenantSizePricing(), nil
	}

	var pricing map[string]float64
	if err := json.Unmarshal(raw, &pricing); err != nil {
		return nil, err
	}
	if len(pricing) == 0 {
		return cloneDefaultTenantSizePricing(), nil
	}
	return sanitizeTenantSizePricing(pricing)
}

func marshalTenantSizeDiscountRules(rules map[string][]TenantSizeDiscountRule) (datatypes.JSON, error) {
	sanitized, err := sanitizeTenantSizeDiscountRules(rules)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(sanitized)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(raw), nil
}

func tenantSizeDiscountRulesMap(raw datatypes.JSON) (map[string][]TenantSizeDiscountRule, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return cloneDefaultTenantSizeDiscountRules(), nil
	}

	var rules map[string][]TenantSizeDiscountRule
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return cloneDefaultTenantSizeDiscountRules(), nil
	}
	return sanitizeTenantSizeDiscountRules(rules)
}

func marshalTenantSizePriceBooks(priceBooks map[string]map[string]TenantCurrencyPriceRule) (datatypes.JSON, error) {
	sanitized, err := sanitizeTenantSizePriceBooks(priceBooks)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(sanitized)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(raw), nil
}

func marshalTenantPricePlans(pricePlans map[string]TenantPricePlan) (datatypes.JSON, error) {
	sanitized, err := sanitizeTenantPricePlans(pricePlans)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(sanitized)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(raw), nil
}

func tenantPricePlansMap(tenant models.Tenant) (map[string]TenantPricePlan, error) {
	if len(strings.TrimSpace(string(tenant.PricePlans))) > 0 {
		var pricePlans map[string]TenantPricePlan
		if err := json.Unmarshal(tenant.PricePlans, &pricePlans); err != nil {
			return nil, err
		}
		if len(pricePlans) > 0 {
			return sanitizeTenantPricePlans(pricePlans)
		}
	}

	return sanitizeTenantPricePlans(cloneDefaultTenantPricePlans())
}

func loadPersistedTenantPricePlan(db *gorm.DB, tenantID, activePlan string) (string, TenantPricePlan, error) {
	tenantID = strings.TrimSpace(tenantID)
	activePlan = strings.TrimSpace(activePlan)
	if tenantID == "" {
		return "", TenantPricePlan{}, errors.New("tenant_id is required for pricing dispatch")
	}
	if activePlan == "" {
		return "", TenantPricePlan{}, errors.New("active_plan is required for pricing dispatch")
	}

	var tenant models.Tenant
	if err := db.Select("price_plans").First(&tenant, "id = ?", tenantID).Error; err != nil {
		return "", TenantPricePlan{}, fmt.Errorf("load tenant pricing plans: %w", err)
	}
	if len(strings.TrimSpace(string(tenant.PricePlans))) == 0 {
		return "", TenantPricePlan{}, errors.New("tenant has no saved pricing plans")
	}

	var stored map[string]TenantPricePlan
	if err := json.Unmarshal(tenant.PricePlans, &stored); err != nil {
		return "", TenantPricePlan{}, fmt.Errorf("decode tenant pricing plans: %w", err)
	}
	stored, err := sanitizeTenantPricePlans(stored)
	if err != nil {
		return "", TenantPricePlan{}, fmt.Errorf("validate tenant pricing plans: %w", err)
	}
	plan, ok := stored[activePlan]
	if !ok {
		return "", TenantPricePlan{}, fmt.Errorf("pricing plan %q is not saved", activePlan)
	}
	return activePlan, plan, nil
}

func priceBooksFromLegacyPricing(pricing map[string]float64, discountRules map[string][]TenantSizeDiscountRule) map[string]map[string]TenantCurrencyPriceRule {
	priceBooks := make(map[string]map[string]TenantCurrencyPriceRule, len(pricing))
	for size, price := range pricing {
		normalizedSize := normalizeTenantSizeKey(size)
		if normalizedSize == "" {
			continue
		}
		rules := discountRules[normalizedSize]
		if len(rules) == 0 {
			rules = []TenantSizeDiscountRule{{MinQuantity: 1, DiscountRate: 1}}
		}
		copiedRules := make([]TenantSizeDiscountRule, len(rules))
		copy(copiedRules, rules)
		priceBooks[normalizedSize] = map[string]TenantCurrencyPriceRule{
			defaultTenantPricingCurrency: {
				Price:         price,
				DiscountRules: copiedRules,
			},
		}
	}
	return priceBooks
}

func tenantSizePriceBooksMap(tenant models.Tenant) (map[string]map[string]TenantCurrencyPriceRule, error) {
	if len(strings.TrimSpace(string(tenant.SizePriceBooks))) > 0 {
		var priceBooks map[string]map[string]TenantCurrencyPriceRule
		if err := json.Unmarshal(tenant.SizePriceBooks, &priceBooks); err != nil {
			return nil, err
		}
		if len(priceBooks) > 0 {
			return sanitizeTenantSizePriceBooks(priceBooks)
		}
	}

	pricing, err := tenantSizePricingMap(tenant.SizePricing)
	if err != nil {
		return nil, err
	}
	discountRules, err := tenantSizeDiscountRulesMap(tenant.SizeDiscountRules)
	if err != nil {
		return nil, err
	}
	return sanitizeTenantSizePriceBooks(priceBooksFromLegacyPricing(pricing, discountRules))
}

func preferredTenantCurrencyForSize(pricesByCurrency map[string]TenantCurrencyPriceRule) string {
	if _, ok := pricesByCurrency[defaultTenantPricingCurrency]; ok {
		return defaultTenantPricingCurrency
	}
	currencies := make([]string, 0, len(pricesByCurrency))
	for currency := range pricesByCurrency {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	if len(currencies) == 0 {
		return ""
	}
	return currencies[0]
}

func legacyPricingFromPriceBooks(priceBooks map[string]map[string]TenantCurrencyPriceRule) map[string]float64 {
	pricing := make(map[string]float64, len(priceBooks))
	for size, pricesByCurrency := range priceBooks {
		currency := preferredTenantCurrencyForSize(pricesByCurrency)
		if currency == "" {
			continue
		}
		pricing[size] = pricesByCurrency[currency].Price
	}
	return pricing
}

func legacyDiscountRulesFromPriceBooks(priceBooks map[string]map[string]TenantCurrencyPriceRule) map[string][]TenantSizeDiscountRule {
	discountRules := make(map[string][]TenantSizeDiscountRule, len(priceBooks))
	for size, pricesByCurrency := range priceBooks {
		currency := preferredTenantCurrencyForSize(pricesByCurrency)
		if currency == "" {
			continue
		}
		rules := pricesByCurrency[currency].DiscountRules
		copiedRules := make([]TenantSizeDiscountRule, len(rules))
		copy(copiedRules, rules)
		discountRules[size] = copiedRules
	}
	return discountRules
}

func supportedCurrenciesFromPriceBooks(priceBooks map[string]map[string]TenantCurrencyPriceRule) []string {
	seen := make(map[string]struct{})
	for _, pricesByCurrency := range priceBooks {
		for currency := range pricesByCurrency {
			seen[currency] = struct{}{}
		}
	}
	currencies := make([]string, 0, len(seen))
	for currency := range seen {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	return currencies
}

func preferredTenantCurrencyForPlan(plan TenantPricePlan) string {
	return preferredTenantCurrencyForSize(plan.Currencies)
}

func pricingFromPricePlans(pricePlans map[string]TenantPricePlan) map[string]float64 {
	pricing := make(map[string]float64, len(pricePlans))
	for plan, pricePlan := range pricePlans {
		currency := preferredTenantCurrencyForPlan(pricePlan)
		if currency == "" {
			continue
		}
		pricing[plan] = pricePlan.Currencies[currency].Price
	}
	return pricing
}

func discountRulesFromPricePlans(pricePlans map[string]TenantPricePlan) map[string][]TenantSizeDiscountRule {
	discountRules := make(map[string][]TenantSizeDiscountRule, len(pricePlans))
	for plan, pricePlan := range pricePlans {
		currency := preferredTenantCurrencyForPlan(pricePlan)
		if currency == "" {
			continue
		}
		rules := pricePlan.Currencies[currency].DiscountRules
		copiedRules := make([]TenantSizeDiscountRule, len(rules))
		copy(copiedRules, rules)
		discountRules[plan] = copiedRules
	}
	return discountRules
}

func supportedCurrenciesFromPricePlans(pricePlans map[string]TenantPricePlan) []string {
	seen := make(map[string]struct{})
	for _, pricePlan := range pricePlans {
		for currency := range pricePlan.Currencies {
			seen[currency] = struct{}{}
		}
	}
	currencies := make([]string, 0, len(seen))
	for currency := range seen {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	return currencies
}

func tenantUnitPriceForSize(tenant models.Tenant, size string) (float64, error) {
	pricing, err := tenantSizePricingMap(tenant.SizePricing)
	if err != nil {
		return 0, err
	}

	normalizedSize := normalizeTenantSizeKey(size)
	price, ok := pricing[normalizedSize]
	if !ok {
		return 0, fmt.Errorf("%w: %s", errUnsupportedPrintSize, strings.TrimSpace(size))
	}
	return price, nil
}

func tenantDiscountRateForSizeAndQuantity(tenant models.Tenant, size string, quantity int) (float64, error) {
	if quantity < 1 {
		quantity = 1
	}

	rulesBySize, err := tenantSizeDiscountRulesMap(tenant.SizeDiscountRules)
	if err != nil {
		return 0, err
	}

	normalizedSize := normalizeTenantSizeKey(size)
	rules, ok := rulesBySize[normalizedSize]
	if !ok {
		if defaultRules, defaultOK := defaultTenantSizeDiscountRules[normalizedSize]; defaultOK {
			rules = defaultRules
		} else {
			return 1, nil
		}
	}

	discountRate := 1.0
	for _, rule := range rules {
		if quantity >= rule.MinQuantity {
			discountRate = rule.DiscountRate
		}
	}
	return discountRate, nil
}
