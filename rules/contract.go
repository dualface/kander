package rules

import (
	"fmt"
	"regexp"
	"strings"
)

type Argument struct {
	Names []string `json:"names"`
	Text  string   `json:"text"`
}

type Example struct {
	Description string `json:"description"`
	Command     string `json:"command"`
}

type Contract struct {
	File        string
	Summary     string
	Description string
	Usage       []string
	Arguments   []Argument
	Examples    []Example
}

const requestSection = "## Request command"

const commandsDir = SnippetsDir + "/commands/"

func ContractFile(command string) string {
	if command == "request" {
		command = "notify"
	}
	return commandsDir + command + ".md"
}

func EmbeddedContract(command string) (Contract, error) {
	data, err := File(ContractFile(command))
	if err != nil {
		return Contract{}, err
	}
	return ParseContract(command, string(data))
}

func ParseContract(command, text string) (Contract, error) {
	sections := splitSections(text)
	contract := Contract{File: ContractFile(command)}
	purpose := sections["## Purpose and users"]
	if command == "request" {
		purpose = sections[requestSection]
	}
	contract.Description = strings.TrimSpace(strings.Join(purpose, "\n"))
	contract.Summary = FirstSentence(contract.Description)

	shared := contract.File == commandsDir+"notify.md"
	contract.Usage = ownLines(CommandSyntaxLines(text), command, shared)
	var err error
	if contract.Arguments, err = parseArguments(sections["## Arguments"]); err != nil {
		return Contract{}, fmt.Errorf("%s: %w", contract.File, err)
	}
	if shared {
		contract.Arguments = argumentsNamedIn(contract.Arguments, contract.Usage)
	}
	if contract.Examples, err = parseExamples(sections["## Examples"]); err != nil {
		return Contract{}, fmt.Errorf("%s: %w", contract.File, err)
	}
	if shared {
		var own []Example
		for _, example := range contract.Examples {
			if strings.HasPrefix(example.Command, "kander "+command+" ") || example.Command == "kander "+command {
				own = append(own, example)
			}
		}
		contract.Examples = own
	}
	return contract, nil
}

func ownLines(lines []string, command string, shared bool) []string {
	var own []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !shared || strings.HasPrefix(line, "kander "+command+" ") || line == "kander "+command {
			own = append(own, line)
		}
	}
	return own
}

func splitSections(text string) map[string][]string {
	sections := map[string][]string{}
	title, fenced := "", false
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		if !fenced && strings.HasPrefix(line, "## ") {
			title = line
			sections[title] = nil
			continue
		}
		if title != "" {
			sections[title] = append(sections[title], line)
		}
	}
	return sections
}

func FirstSentence(text string) string {
	text = strings.TrimSpace(text)
	inCode := false
	for i, r := range text {
		switch {
		case r == '`':
			inCode = !inCode
		case r == '.' && !inCode:
			if rest := text[i+1:]; rest == "" || rest[0] == ' ' || rest[0] == '\n' {
				return text[:i+1]
			}
		}
	}
	return text
}

var argumentEntry = regexp.MustCompile("^- (`[^`]+`(?:, `[^`]+`)*): (\\S.*)$")

var argumentName = regexp.MustCompile("`([^`]+)`")

func parseArguments(lines []string) ([]Argument, error) {
	var entries []Argument
	var body []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			body = append(body, line)
		}
	}
	if len(body) == 1 && body[0] == "None." {
		return nil, nil
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("the Arguments section is empty; write None. when the command has no arguments")
	}
	for _, line := range body {
		switch match := argumentEntry.FindStringSubmatch(line); {
		case match != nil:
			var names []string
			for _, name := range argumentName.FindAllStringSubmatch(match[1], -1) {
				names = append(names, name[1])
			}
			entries = append(entries, Argument{Names: names, Text: match[2]})
		case strings.HasPrefix(line, " ") && len(entries) > 0:
			entries[len(entries)-1].Text += " " + strings.TrimSpace(line)
		default:
			return nil, fmt.Errorf("the Arguments section holds a line that is not an argument entry: %q", line)
		}
	}
	return entries, nil
}

func argumentsNamedIn(arguments []Argument, usage []string) []Argument {
	words := map[string]bool{}
	for _, line := range usage {
		for word := range strings.FieldsSeq(line) {
			words[trimWord(word)] = true
		}
	}
	var kept []Argument
	for _, argument := range arguments {
		for _, name := range argument.Names {
			if first := strings.Fields(name); len(first) > 0 && words[trimWord(first[0])] {
				kept = append(kept, argument)
				break
			}
		}
	}
	return kept
}

func trimWord(word string) string {
	return strings.TrimSuffix(strings.Trim(word, "[]()<>,"), "...")
}

func parseExamples(lines []string) ([]Example, error) {
	var examples []Example
	fenced, description := false, ""
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "```"):
			fenced = !fenced
		case !fenced:
		case strings.TrimSpace(line) == "":
			if description != "" {
				return nil, fmt.Errorf("the example %q has no command", description)
			}
		case strings.HasPrefix(line, "# "):
			if description != "" {
				return nil, fmt.Errorf("the example %q has no command", description)
			}
			description = strings.TrimPrefix(line, "# ")
		case description == "":
			return nil, fmt.Errorf("the command %q has no description line above it", line)
		default:
			examples = append(examples, Example{Description: description, Command: line})
			description = ""
		}
	}
	if description != "" {
		return nil, fmt.Errorf("the example %q has no command", description)
	}
	return examples, nil
}

func SyntaxPaths(line string) []string {
	words := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "kander "))
	prefixes := [][]string{{}}
	for _, word := range words {
		if strings.HasPrefix(word, "-") || strings.HasPrefix(word, "[") || strings.HasPrefix(word, "(") {
			break
		}
		choices := []string{word}
		switch {
		case strings.HasPrefix(word, "<") && strings.Contains(word, "|"):
			choices = strings.Split(strings.Trim(word, "<>"), "|")
		case strings.HasPrefix(word, "<"), word == strings.ToUpper(word) && strings.ToLower(word) != word:
			choices = nil
		case strings.Contains(word, "|"):
			choices = strings.Split(word, "|")
		}
		if choices == nil {
			break
		}
		var next [][]string
		for _, prefix := range prefixes {
			for _, choice := range choices {
				next = append(next, append(append([]string(nil), prefix...), choice))
			}
		}
		prefixes = next
	}
	paths := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		paths = append(paths, strings.Join(prefix, " "))
	}
	return paths
}

func CommandOrder() []string {
	data, err := File(commandsDir + "INDEX.md")
	if err != nil {
		return nil
	}
	var order []string
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			order = append(order, name)
		}
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "kander ") {
			continue
		}
		name := strings.Fields(line)[1]
		add(name)
		if name == "notify" {
			add("request")
		}
	}
	return order
}
