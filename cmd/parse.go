package cmd

import (
	"fmt"
	"strconv"

	"github.com/mathisarends/huego/internal/hue"
)

func parseFloat(value, name string) (float64, error) {
	f, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: expected a number", name, value)
	}
	return f, nil
}

func parseInt(value, name string) (int, error) {
	i, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: expected a whole number", name, value)
	}
	return i, nil
}

func parsePercentage(value, name string) (float64, error) {
	percentage, err := parseFloat(value, name)
	if err != nil {
		return 0, err
	}
	if percentage < 0 || percentage > 100 {
		return 0, fmt.Errorf("invalid %s %q: must be between 0 and 100", name, value)
	}
	return percentage, nil
}

func parseKelvin(value string) (int, error) {
	kelvin, err := parseInt(value, "kelvin")
	if err != nil {
		return 0, err
	}
	if kelvin < hue.KelvinMinimum || kelvin > hue.KelvinMaximum {
		return 0, fmt.Errorf("invalid kelvin %q: must be between %d and %d", value, hue.KelvinMinimum, hue.KelvinMaximum)
	}
	return kelvin, nil
}
