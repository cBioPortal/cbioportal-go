package validate

import (
	"encoding/base64"
	"io"
	"sort"
	"strconv"
	"strings"
)

// The HTML report is the page validateData.py's --html_table writes from
// cbioportal-core's validation_report_template.html.jinja: the same
// markup, character for character, filled in here without a template
// engine.

const htmlHead = `<!DOCTYPE html>
<html lang="en">
<!--
  Copyright (c) 2016 The Hyve B.V.
  This code is licensed under the GNU Affero General Public License as
  published by the Free Software Foundation, version 3,
  or (at your option) any later version.
-->

<head>
  <meta charset="utf-8">
  <meta http-equiv="X-UA-Compatible" content="IE=edge">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <link rel="stylesheet" href="https://maxcdn.bootstrapcdn.com/bootstrap/3.3.6/css/bootstrap.min.css" integrity="sha384-1q8mTJOASx8j1Au+a5WDVnPi2lkFfwwEAa8hDDdjZlpLegxhjVME1fgjWPGmkzs7" crossorigin="anonymous">
  <link rel="stylesheet" href="https://maxcdn.bootstrapcdn.com/bootstrap/3.3.6/css/bootstrap-theme.min.css" integrity="sha384-fLW2N01lMqjakBkx3l/M9EahuwpSfeNvV63J5ezn3uZzapT0u7EYsXMjQV+0En5r" crossorigin="anonymous">
  <style type="text/css">
    .jumbotron {
      text-align: center;
      border: 5px solid #eeeeee;
      background-color: white !important;
    }

    .panel-heading .badge {
      float: right;
    }

    div.panel-body > :last-child {
      margin-bottom: 0;
    }

    .header-icon {
      float: left;
      margin-right: .5em;
    }
  </style>
  <!--[if lt IE 9]>
    <script src="https://oss.maxcdn.com/html5shiv/3.7.2/html5shiv.min.js"></script>
  <![endif]-->
  <title>cBioPortal validation report: study in '{{study}}'</title>
</head>

<body>
  <script src="https://code.jquery.com/jquery-1.12.1.min.js"></script>
  <script src="https://maxcdn.bootstrapcdn.com/bootstrap/3.3.6/js/bootstrap.min.js" integrity="sha384-0mSbJDEHialfmuBBQP6A4Qrprq5OVfW37PRR3j5ELqxss1yVqOtnepnHVP9aJ7xS" crossorigin="anonymous"></script>
  <div class="container">
    <div class="header">
      <div class="jumbotron">
        <h1>cBioPortal validation report</h1>
        <p>Study directory:<br />{{study}}</p>
        <p>For details, please see <a href='https://github.com/cbioportal/cbioportal/blob/master/docs/File-Formats.md'>the documentation on file formats supported by cBioPortal</a></p>
        <p>cBioPortal version {{version}}</p>
      </div>
    </div>


    <div class="panel panel-default">
    <div class="panel-body">
    <div class="alert alert-{{level}}">
      Validation status:
      <strong>
        {{status}}
      </strong>
    </div>

    <div class="panel-group" id="accordion" role="tablist" aria-multiselectable="true">
`

const htmlGroupHead = `      <div class="panel panel-{{level}}">
        <div class="panel-heading" role="tab"
             id="heading_{{id}}">
          <span class="header-icon">{{icon}}</span>
          <a role="button" data-toggle="collapse" aria-expanded="true"
             href="#collapse_{{id}}",
             aria-controls="collapse_{{id}}">
            <span class="badge">{{count}}</span>
            <h4 class="panel-title">{{name}}</h4>
          </a>
        </div>
        <div class="panel-collapse collapse" role="tabpanel"
             id="collapse_{{id}}"
             aria-labelledby="heading_{{id}}">
          <div class="panel-body">
            <table class="table">
            <thead>
              <tr>
                <th></th>
                <th>Line Number</th>
                <th>Column Number</th>
                <th>Message</th>
                <th>Value Encountered</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
`

const htmlGroupFoot = `            </tbody>
            </table>
          </div>
        </div>
      </div>

`

const htmlModalHead = `<!-- Trigger/Open The Modal -->
                        <a href="#showValues" data-toggle="modal" data-backdrop="false" data-target=".{{modal}}">See all {{n}} values </a>

                        <div class="modal fade {{modal}}" tabindex="-1" role="dialog" aria-labelledby="myLargeModalLabel">
                          <div class="modal-dialog modal-lg" role="document">
                            <div class="modal-content">
                              <div class="modal-header">
                                <button type="button" class="close" data-dismiss="modal" aria-label="Close"><span aria-hidden="true">&times;</span></button>
                                <h4 class="modal-title" id="gridSystemModalLabel">Listing all values for the message: {{msg}}</h4>
                              </div>
                              <div class="modal-body">
                                <table class="table">
                                  <thead>
                                    <tr>
                                      <th>Line Number</th>
                                      <th>Column Number</th>
                                      <th>Value Encountered</th>
                                    </tr>
                                  </thead>
                                  <tbody>
`

const htmlModalFoot = `                                  </tbody>
                                </table>
                              </div>
                            </div>
                          </div>
                        </div>`

const htmlFoot = `
    </div>
    </div>
    </div>
    <div class="panel panel-default">
      <div class="panel-heading">
        <h4 class="panel-title">Legend</h4>
      </div>
      <div class="panel-body">
        <p>
	  Click on a filename below to see a table of messages about the data
	  in the file. The colors in the tables have the following meanings:
        </p>
        <table class="table">
          <tbody>
            <tr class="danger">
              <td>{{danger}}</td>
              <td><strong>Error:</strong> cBioPortal will not know how to load this, please revise or remove</td>
            </tr>
            <tr class="warning">
              <td>{{warning}}</td>
              <td><strong>Warning:</strong> possible cause of confusion, please check whether this is intended</td>
            </tr>
            <tr class="success">
              <td>{{success}}</td>
              <td><strong>Info:</strong> this looks good, no action required</td>
            </tr>
            <tr class="info">
              <td>{{info}}</td>
              <td><strong>Verbose output:</strong> details on the progress of the validation script</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</body>
</html>`

// fill replaces each {{name}} in s.
func fill(s string, kv ...string) string {
	pairs := make([]string, 0, len(kv))
	for i := 0; i+1 < len(kv); i += 2 {
		pairs = append(pairs, "{{"+kv[i]+"}}", kv[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// levelClass is the Bootstrap class the report gives a message level.
func levelClass(l Level) string {
	switch l {
	case Error, Critical:
		return "danger"
	case Warning:
		return "warning"
	case Info:
		return "success"
	}
	return "info"
}

func levelIcon(class string) string {
	glyph := map[string]string{"danger": "glyphicon-remove", "warning": "glyphicon-warning-sign", "success": "glyphicon-ok", "info": "glyphicon-cog"}[class]
	alt := map[string]string{"danger": "Error", "warning": "Warning", "success": "Info", "info": "Debug"}[class]
	return `<span class="glyphicon ` + glyph + `" aria-hidden="true"></span><span class="sr-only">` + alt + `</span>`
}

// escape is Jinja2's |e filter.
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;").Replace

// aggregated is the template's format_aggregated: one value, or up to
// three of a list followed by an ellipsis.
func aggregated(vals []string) string {
	switch len(vals) {
	case 0:
		return "&ndash;"
	case 1:
		return escape(vals[0])
	}
	if len(vals) > 3 {
		return escape(strings.Join(vals[:3], ", ")) + "&hellip;"
	}
	return escape(strings.Join(vals, ", "))
}

func intStrings(vals []int) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = strconv.Itoa(v)
	}
	return out
}

// WriteHTML writes the HTML report of the messages, as validateData.py's
// --html_table does. studyDir is the study as given on the command line
// and version the portal's version as the report shows it.
func (l *Log) WriteHTML(w io.Writer, studyDir, version string) error {
	var b strings.Builder
	maxLevel := Level(-1)
	for _, g := range l.groups {
		maxLevel = max(maxLevel, g.level)
	}
	level := "info"
	status := "Unknown"
	switch {
	case maxLevel >= Error:
		level, status = "danger", "Failed"
	case maxLevel == Warning:
		level, status = "warning", "Please check"
	case maxLevel == Info:
		level, status = "success", "Success"
	}
	b.WriteString(fill(htmlHead, "study", studyDir, "version", version, "level", level, "status", status))

	// The messages without a file, then those of each file. Jinja2's
	// groupby groups and orders the files ignoring case, and names each
	// group after its first message's file.
	var general []*group
	byFile := map[string][]*group{}
	var keys []string
	for _, g := range l.groups {
		if !g.hasFile {
			general = append(general, g)
			continue
		}
		k := strings.ToLower(g.file)
		if _, ok := byFile[k]; !ok {
			keys = append(keys, k)
		}
		byFile[k] = append(byFile[k], g)
	}
	sort.Strings(keys)
	l.htmlGroup(&b, "General", general)
	b.WriteString("\n")
	for _, k := range keys {
		l.htmlGroup(&b, l.relPath(byFile[k][0].file), byFile[k])
	}
	b.WriteString(fill(htmlFoot, "danger", levelIcon("danger"), "warning", levelIcon("warning"), "success", levelIcon("success"), "info", levelIcon("info")))
	_, err := io.WriteString(w, b.String())
	return err
}

func (l *Log) htmlGroup(b *strings.Builder, name string, groups []*group) {
	fileLevel := "info"
	for _, g := range groups {
		switch c := levelClass(g.level); {
		case c == "danger":
			fileLevel = c
		case c == "warning" && fileLevel != "danger":
			fileLevel = c
		case c == "success" && fileLevel == "info":
			fileLevel = c
		}
	}
	id := strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(name)), "=")
	b.WriteString(fill(htmlGroupHead, "level", fileLevel, "id", id, "icon", levelIcon(fileLevel), "count", strconv.Itoa(len(groups)), "name", escape(name)))
	for i, g := range groups {
		all := g.all
		if all == nil {
			all = &groupValues{}
		}
		class := levelClass(g.level)
		b.WriteString(`              <tr class="` + class + `">
                <td>` + levelIcon(class) + `</td>
                <td>`)
		if g.hasLine {
			b.WriteString(aggregated(intStrings(all.lines)))
		} else {
			b.WriteString("&ndash;")
		}
		b.WriteString("</td>\n                <td>")
		cols := "&ndash;"
		if g.hasCol {
			cols = aggregated(intStrings(all.cols))
		}
		b.WriteString(cols)
		if len(all.names) > 0 {
			b.WriteString(" <br/>Column names: " + aggregated(all.names))
		}
		b.WriteString("</td>\n                <td>" + escape(g.msg) + "</td>\n                <td>")
		if g.hasCaus {
			b.WriteString(aggregated(all.causes))
		} else {
			b.WriteString("&ndash;")
		}
		b.WriteString("</td>\n                <td>")
		if len(all.tuples) > 3 {
			stem, _, ok := cutLast(name, ".")
			if !ok {
				stem = name
			}
			modal := "modal" + stem + strconv.Itoa(i+1) + "value"
			b.WriteString(fill(htmlModalHead, "modal", modal, "n", strconv.Itoa(len(all.tuples)), "msg", escape(g.msg)))
			for _, t := range all.tuples {
				cell := func(has bool, v string) string {
					if !has {
						return "&ndash;"
					}
					return escape(v)
				}
				b.WriteString("                                      <tr>\n                                        <td>" + cell(t.hasLine, strconv.Itoa(t.line)) +
					"</td>\n                                        <td>" + cell(t.hasCol, strconv.Itoa(t.col)) +
					"</td>\n                                        <td>" + cell(t.hasCause, t.cause) + "</td>\n                                      </tr>\n")
			}
			b.WriteString(htmlModalFoot)
		}
		b.WriteString("</td>\n              </tr>\n")
	}
	b.WriteString(htmlGroupFoot)
}

// cutLast is Python's str.rsplit(sep, 1).
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}
