package protocol

import "testing"

func TestAQuestionPromptIsAnsweredOnlyWithAnAnswerToEachQuestion(t *testing.T) {
	prompt := Prompt{Tool: questionTool, Input: []byte(`{"questions":[{"question":"Which color?"},{"question":"Which size?"}]}`)}
	for name, test := range map[string]struct {
		answers  map[string]string
		accepted bool
	}{
		"every question":   {map[string]string{"Which color?": "Blue", "Which size?": "Small"}, true},
		"one left out":     {map[string]string{"Which color?": "Blue"}, false},
		"one not asked":    {map[string]string{"Which color?": "Blue", "Which size?": "Small", "Which shape?": "Round"}, false},
		"only an approval": {nil, false},
	} {
		if err := prompt.Check(PromptAnswer{Allow: true, Answers: test.answers}); (err == nil) != test.accepted {
			t.Errorf("%s: %v", name, err)
		}
	}
}
