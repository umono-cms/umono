package view

type ViewData interface {
	Key() string
	Value() any
}

func View(vd ...ViewData) map[string]any {
	output := map[string]any{}
	for _, d := range vd {
		output[d.Key()] = d.Value()
	}
	return output
}
