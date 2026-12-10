package link

// What the server and the tool say to each other about a project's folder,
// for Sprintless Coder.

// Hello is what the tool says about its machine when the line opens.
type Hello struct {
	Machine  string `json:"machine"`
	Platform string `json:"platform"`
	// Whether Claude Code is installed here, and which version.
	Claude        bool   `json:"claude"`
	ClaudeVersion string `json:"claudeVersion,omitempty"`
	// Managed is true for a development environment the server itself runs.
	Managed bool `json:"managed,omitempty"`
}

// TreeFile is a file in a project's folder, as the editor lists it.
type TreeFile struct {
	Path string `json:"path"`
	// How it differs from the last commit: M changed, A new, D deleted, or
	// nothing.
	Status string `json:"status,omitempty"`
}

// Tree is the files of a project's folder that git does not leave out.
type Tree struct {
	Branch string     `json:"branch"`
	Files  []TreeFile `json:"files"`
	// Truncated is true when the folder holds more files than are shown.
	Truncated bool `json:"truncated,omitempty"`
	// What the folder has that the branch on GitHub does not, in words.
	Unsynced string `json:"unsynced,omitempty"`
}

// File is a file as the editor is given it.
type File struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Hash    string `json:"hash,omitempty"`
	// Missing is true when there is no such file; Binary and TooLarge when
	// there is one the editor cannot show.
	Missing  bool `json:"missing,omitempty"`
	Binary   bool `json:"binary,omitempty"`
	TooLarge bool `json:"tooLarge,omitempty"`
}

// Conflict is what a write answers when the file is no longer what the
// editor last saw: somebody else wrote it in between.
const Conflict = "conflict"

// Match is a line of a file that holds what was searched for.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}
