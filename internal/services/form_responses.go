package services

import (
	"encoding/csv"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// FormResponseFilter narrows a form's responses. The response list and the
// export both use it, so a file holds what the list shows.
type FormResponseFilter struct {
	Search string
	// Status is "read", "unread", or empty for both.
	Status string
	Locale string
	// Spam limits the result to spam, or to everything else. Nil means both.
	Spam *bool
	// Answers holds the accepted values per dropdown or checkbox field key.
	Answers map[string][]string
}

// FormResponsesQuery selects the responses of form that match filter, in no
// particular order. A filter that cannot be applied is an error rather than
// ignored, because dropping it would return people who should be left out.
func FormResponsesQuery(db *gorm.DB, form *models.Form, filter FormResponseFilter) (*gorm.DB, error) {
	query := db.Model(&models.FormResponse{}).Where("form_id = ? AND site_id = ?", form.ID, form.SiteID)
	switch filter.Status {
	case "":
	case "unread":
		query = query.Where("read_at IS NULL")
	case "read":
		query = query.Where("read_at IS NOT NULL")
	default:
		return nil, apperror.Invalid("status must be read or unread")
	}
	if filter.Search != "" {
		query = query.Where("payload::text ILIKE ?", "%"+filter.Search+"%")
	}
	if filter.Locale != "" {
		query = query.Where("locale_code = ?", filter.Locale)
	}
	if filter.Spam != nil {
		query = query.Where("is_spam = ?", *filter.Spam)
	}
	if len(filter.Answers) == 0 {
		return query, nil
	}

	schema, err := ParseFormSchema(form.Schema)
	if err != nil {
		return nil, err
	}
	for key, values := range filter.Answers {
		field := schema.field(key)
		switch {
		case field == nil:
			return nil, apperror.Invalidf("this form has no field %q to filter by", key)
		case field.Type == "select":
			query = query.Where("payload ->> ?::text IN ?", key, values)
		case field.Type == "checkbox":
			if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
				return nil, apperror.Invalidf("filter for %q must be true or false", key)
			}
			// Frontends often send nothing for an unticked box, so "not
			// ticked" includes responses without an answer.
			condition := "payload -> ?::text IS NOT DISTINCT FROM 'true'::jsonb"
			if values[0] == "false" {
				condition = "payload -> ?::text IS DISTINCT FROM 'true'::jsonb"
			}
			query = query.Where(condition, key)
		default:
			return nil, apperror.Invalidf("field %q cannot be filtered; only dropdown and checkbox fields can", key)
		}
	}
	return query, nil
}

// formatFormAnswer formats one submitted value for reading. It is empty for a
// field that was left blank. optionLabel may translate a dropdown's label.
func formatFormAnswer(field *FormField, value interface{}, yes, no string, optionLabel func(field, value, base string) string) string {
	if field == nil {
		return ""
	}
	switch value := value.(type) {
	case string:
		index := slices.IndexFunc(field.Options, func(option FormFieldOption) bool { return option.Value == value })
		if index < 0 {
			return strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
		}
		if optionLabel == nil {
			return field.Options[index].Label
		}
		return optionLabel(field.Key, value, field.Options[index].Label)
	case bool:
		if value {
			return yes
		}
		return no
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return ""
	}
}

// FormExportColumns picks what an export contains.
type FormExportColumns struct {
	// Fields holds field keys. Empty means every field of the form.
	Fields    []string
	Submitted bool
	Locale    bool
}

// A response can be 1 MB, so a batch stays as small as the largest list page.
const formExportBatch = 100

// FormResponseExport writes matching responses as CSV, newest first. It reads
// them in batches and holds no database connection while the client downloads.
type FormResponseExport struct {
	query   *gorm.DB
	columns FormExportColumns
	fields  []FormField
	batch   []models.FormResponse
}

// NewFormResponseExport prepares an export and loads its first responses, so
// that most failures surface before anything is sent. Spam is always left out:
// the addresses in it are not people who asked for anything.
func NewFormResponseExport(db *gorm.DB, form *models.Form, filter FormResponseFilter, columns FormExportColumns) (*FormResponseExport, error) {
	spam := false
	filter.Spam = &spam
	query, err := FormResponsesQuery(db, form, filter)
	if err != nil {
		return nil, err
	}
	schema, err := ParseFormSchema(form.Schema)
	if err != nil {
		return nil, err
	}
	for _, key := range columns.Fields {
		if schema.field(key) == nil {
			return nil, apperror.Invalidf("this form has no field %q to export", key)
		}
	}
	export := &FormResponseExport{
		query:   query.Select("id", "payload", "submitted_at", "locale_code").Session(&gorm.Session{}),
		columns: columns,
	}
	for _, field := range schema.Fields {
		if len(columns.Fields) == 0 || slices.Contains(columns.Fields, field.Key) {
			export.fields = append(export.fields, field)
		}
	}
	return export, export.next()
}

// next replaces the batch with the one after it.
func (e *FormResponseExport) next() error {
	query := e.query
	if count := len(e.batch); count > 0 {
		last := e.batch[count-1]
		query = query.Where("(submitted_at, id) < (?, ?)", last.SubmittedAt, last.ID)
	}
	e.batch = nil
	return query.Order("submitted_at DESC, id DESC").Limit(formExportBatch).Find(&e.batch).Error
}

// Headings returns the column titles in file order.
func (e *FormResponseExport) Headings() []string {
	var headings []string
	if e.columns.Submitted {
		headings = append(headings, "Submitted (UTC)")
	}
	if e.columns.Locale {
		headings = append(headings, "Language")
	}
	for _, field := range e.fields {
		headings = append(headings, field.Label)
	}
	return headings
}

func (e *FormResponseExport) row(response *models.FormResponse) []string {
	var row []string
	if e.columns.Submitted {
		row = append(row, response.SubmittedAt.UTC().Format(time.DateTime))
	}
	if e.columns.Locale {
		locale := ""
		if response.LocaleCode != nil {
			locale = *response.LocaleCode
		}
		row = append(row, locale)
	}
	for i := range e.fields {
		field := &e.fields[i]
		row = append(row, formatFormAnswer(field, response.Payload[field.Key], "Yes", "No", nil))
	}
	return row
}

// WriteCSV writes the file. After an error it is incomplete.
func (e *FormResponseExport) WriteCSV(w io.Writer) error {
	// Excel reads a CSV file as UTF-8 only when it starts with this mark.
	if _, err := io.WriteString(w, "\uFEFF"); err != nil {
		return err
	}
	writer := csv.NewWriter(w)
	writer.UseCRLF = true
	write := func(row []string) error {
		for i, cell := range row {
			row[i] = safeCSVCell(cell)
		}
		return writer.Write(row)
	}
	if err := write(e.Headings()); err != nil {
		return err
	}
	for len(e.batch) > 0 {
		for i := range e.batch {
			if err := write(e.row(&e.batch[i])); err != nil {
				return err
			}
		}
		if err := e.next(); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// plainNumberPattern matches cells such as phone numbers and negative numbers,
// which start like a formula but cannot call one.
var plainNumberPattern = regexp.MustCompile(`^[+\-0-9().\s]+$`)

// safeCSVCell keeps a spreadsheet from running a visitor's answer as a formula
// by putting an apostrophe in front, which makes it text.
func safeCSVCell(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@", rune(cell[0])) && !plainNumberPattern.MatchString(cell) {
		return "'" + cell
	}
	return cell
}
