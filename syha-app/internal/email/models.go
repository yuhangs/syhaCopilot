package email

import "time"

// Email represents a single email message.
type Email struct {
	UID         string          `json:"uid"`
	MessageID   string          `json:"message_id"`
	Subject     string          `json:"subject"`
	From        string          `json:"from"`
	To          []string        `json:"to"`
	CC          []string        `json:"cc"`
	Date        time.Time       `json:"date"`
	BodyText    string          `json:"body_text"`
	BodyHTML    string          `json:"body_html,omitempty"`
	Attachments []Attachment    `json:"attachments,omitempty"`
	Flags       []string        `json:"flags,omitempty"` // e.g. "\\Seen", "\\Answered"
	Size        int64           `json:"size"`
	Folder      string          `json:"folder"`
}

// Attachment represents an email attachment.
type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	ContentID   string `json:"content_id,omitempty"`
}

// SearchParams defines email search criteria.
type SearchParams struct {
	Folder       string    `json:"folder,omitempty"`        // IMAP folder name, default "INBOX"
	From         string    `json:"from,omitempty"`          // sender contains
	To           string    `json:"to,omitempty"`            // recipient contains
	Subject      string    `json:"subject,omitempty"`       // subject contains
	BodyContains string    `json:"body_contains,omitempty"` // body text contains
	Since        time.Time `json:"since,omitempty"`         // after this date
	Before       time.Time `json:"before,omitempty"`        // before this date
	UnreadOnly   bool      `json:"unread_only"`             // only unread
	MaxResults   int       `json:"max_results"`             // limit results
}

// FolderInfo describes an IMAP folder.
type FolderInfo struct {
	Name        string `json:"name"`
	Delimiter   string `json:"delimiter"`
	Total       int    `json:"total"`
	Unread      int    `json:"unread"`
	Recent      int    `json:"recent"`
}

// TestResult holds the result of a connection test.
type TestResult struct {
	Success    bool   `json:"success"`
	ReceiveOK  bool   `json:"receive_ok"`
	SendOK     bool   `json:"send_ok"`
	ReceiveMsg string `json:"receive_msg"`
	SendMsg    string `json:"send_msg"`
}

// SendParams defines parameters for sending an email.
type SendParams struct {
	To          []string     `json:"to"`
	CC          []string     `json:"cc,omitempty"`
	BCC         []string     `json:"bcc,omitempty"`
	Subject     string       `json:"subject"`
	BodyText    string       `json:"body_text"`
	BodyHTML    string       `json:"body_html,omitempty"`
	Attachments []AttachFile `json:"attachments,omitempty"`
}

// AttachFile describes a file to attach when sending.
type AttachFile struct {
	FilePath string `json:"file_path"`
	Filename string `json:"filename,omitempty"` // optional override
}
