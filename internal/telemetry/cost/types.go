package cost

// UsageUnit represents the unit of measurement for model usage
type UsageUnit string

const (
	UsageUnitTokens       UsageUnit = "TOKENS"
	UsageUnitCharacters   UsageUnit = "CHARACTERS"
	UsageUnitMilliseconds UsageUnit = "MILLISECONDS"
	UsageUnitSeconds      UsageUnit = "SECONDS"
	UsageUnitImages       UsageUnit = "IMAGES"
	UsageUnitRequests     UsageUnit = "REQUESTS"
)

// CostBreakdown represents the detailed cost breakdown for a model invocation
type CostBreakdown struct {
	InputCost  float64 // Cost for input/prompt tokens in USD
	OutputCost float64 // Cost for output/completion tokens in USD
	TotalCost  float64 // Total cost in USD

	// Usage details
	InputUnits  int64     // Number of input units (e.g., tokens)
	OutputUnits int64     // Number of output units (e.g., tokens)
	TotalUnits  int64     // Total units
	Unit        UsageUnit // Unit of measurement

	// Pricing information
	InputPricePer1K  float64 // Input price per 1K units
	OutputPricePer1K float64 // Output price per 1K units

	// Model information
	Provider  string
	Model     string
	ModelInfo string // Additional model info (e.g., "gpt-4o-mini-2024-07-18 → gpt-4o-mini")
}

// UsageDetails represents detailed usage metrics for Langfuse compatibility
type UsageDetails map[string]int64

// CostDetails represents detailed cost metrics for Langfuse compatibility
type CostDetails map[string]float64

// ToUsageDetails converts usage information to Langfuse format
func (c *CostBreakdown) ToUsageDetails() UsageDetails {
	return UsageDetails{
		"input":  c.InputUnits,
		"output": c.OutputUnits,
		"total":  c.TotalUnits,
	}
}

// ToCostDetails converts cost information to Langfuse format
func (c *CostBreakdown) ToCostDetails() CostDetails {
	return CostDetails{
		"input":  c.InputCost,
		"output": c.OutputCost,
		"total":  c.TotalCost,
	}
}

