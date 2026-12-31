package erpwire

type RuntimeUsage struct {
	Calls   int    `json:"calls"`
	Metered int    `json:"metered"`
	Input   *int64 `json:"input"`
	Output  *int64 `json:"output"`
}

func (u *RuntimeUsage) Observe(input, output *int64) {
	u.Calls++
	if input == nil || output == nil || *input < 0 || *output < 0 || *input > MaxSafeInteger || *output > MaxSafeInteger {
		return
	}
	var inputs, outputs int64
	if u.Input != nil {
		inputs, outputs = *u.Input, *u.Output
	}
	if *input > MaxSafeInteger-inputs || *output > MaxSafeInteger-outputs {
		return
	}
	inputs += *input
	outputs += *output
	u.Metered++
	u.Input, u.Output = &inputs, &outputs
}
