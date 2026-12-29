package protocol

import "testing"

func TestAPromptIsAnsweredOnlyWithAnAnswerThatEachQuestionTakes(t *testing.T) {
	prompt := Prompt{Questions: []Question{{Options: []Option{{Label: "Red"}, {Label: "Blue"}}}, {Options: []Option{{Label: "Small"}}, FreeText: true}}}
	for name, test := range map[string]struct {
		answers  []string
		accepted bool
	}{
		"options":                      {[]string{"Blue", "Small"}, true},
		"own words where they fit":     {[]string{"Blue", "As big as a desk"}, true},
		"own words where they do not":  {[]string{"Green", "Small"}, false},
		"a question without an answer": {[]string{"Blue"}, false},
		"an empty answer":              {[]string{"Blue", ""}, false},
	} {
		if err := prompt.Check(test.answers); (err == nil) != test.accepted {
			t.Errorf("%s: %v", name, err)
		}
	}
}
