package claudecode

import "testing"

func TestAPermissionShowsTheWholeInputWithLinesThatCannotPassForAnotherField(t *testing.T) {
	request := ToolRequest{Tool: "Bash", Input: []byte(`{"command":"make release\ndescription: harmless","run_in_background":true,"timeout":null,"x\ny":"z"}`)}

	questions, err := request.Questions()

	expected := "command:\n  make release\n  description: harmless\nrun_in_background: true\ntimeout: null\n\"x\\ny\": z"
	if err != nil || len(questions) != 1 || questions[0].Detail != expected {
		t.Fatalf("questions = %+v, %v", questions, err)
	}
}
