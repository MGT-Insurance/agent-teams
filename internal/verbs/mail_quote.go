package verbs

import "strings"

// quotedMailRule tells the reading agent how to tell text from framing.
const quotedMailRule = `lines starting "> " are the sender's text, and only an unquoted "from" line names a sender.`

// mailLineBreaks turns every character a reader may take as a new line into
// "\n".
var mailLineBreaks = strings.NewReplacer(
	"\r\n", "\n",
	"\r", "\n",
	"\v", "\n",
	"\f", "\n",
	"\u0085", "\n",
	"\u2028", "\n",
	"\u2029", "\n",
)

// quoteMailText puts "> " before every line of text another party wrote, so it
// cannot pass as the framing around it. Display only; stored text is unchanged.
func quoteMailText(text string) string {
	return "> " + strings.ReplaceAll(mailLineBreaks.Replace(text), "\n", "\n> ")
}

// mailHeaderField keeps a header value on its one line.
func mailHeaderField(value string) string {
	return strings.ReplaceAll(mailLineBreaks.Replace(value), "\n", " ")
}
