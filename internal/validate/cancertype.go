package validate

import (
	"fmt"
	"strings"
)

var cancerTypeCols = []string{"type_of_cancer", "name", "color", "parent_type_of_cancer"}

// cssColors are the CSS3 color keywords a cancer type's color may be.
var cssColors = map[string]bool{}

func init() {
	for c := range strings.FieldsSeq(`aliceblue antiquewhite aqua aquamarine azure beige bisque black
		blanchedalmond blue blueviolet brown burlywood cadetblue chartreuse chocolate coral
		cornflowerblue cornsilk crimson cyan darkblue darkcyan darkgoldenrod darkgray darkgreen
		darkgrey darkkhaki darkmagenta darkolivegreen darkorange darkorchid darkred darksalmon
		darkseagreen darkslateblue darkslategray darkslategrey darkturquoise darkviolet deeppink
		deepskyblue dimgray dimgrey dodgerblue firebrick floralwhite forestgreen fuchsia gainsboro
		ghostwhite gold goldenrod gray green greenyellow grey honeydew hotpink indianred indigo
		ivory khaki lavender lavenderblush lawngreen lemonchiffon lightblue lightcoral lightcyan
		lightgoldenrodyellow lightgray lightgreen lightgrey lightpink lightsalmon lightseagreen
		lightskyblue lightslategray lightslategrey lightsteelblue lightyellow lime limegreen linen
		magenta maroon mediumaquamarine mediumblue mediumorchid mediumpurple mediumseagreen
		mediumslateblue mediumspringgreen mediumturquoise mediumvioletred midnightblue mintcream
		mistyrose moccasin navajowhite navy oldlace olive olivedrab orange orangered orchid
		palegoldenrod palegreen paleturquoise palevioletred papayawhip peachpuff peru pink plum
		powderblue purple red rosybrown royalblue saddlebrown salmon sandybrown seagreen seashell
		sienna silver skyblue slateblue slategray slategrey snow springgreen steelblue tan teal
		thistle tomato turquoise violet wheat white whitesmoke yellow yellowgreen rebeccapurple`) {
		cssColors[c] = true
	}
}

// cancerTypes is CancerTypeValidator: a file of cancer type definitions
// without a header, the first line being data too.
type cancerTypes struct {
	*base
	defined []string
}

func newCancerTypes(v *validator, m *meta) *cancerTypes {
	f := newBase(v, m)
	f.allowBlanks = true
	return &cancerTypes{base: f}
}

func (c *cancerTypes) header(cols []string) int {
	c.cols, c.numCols = cancerTypeCols, len(cancerTypeCols)
	c.line(splitTabs([]byte(strings.Join(cols, "\t")), nil))
	return 0
}

func (c *cancerTypes) line(fields [][]byte) {
	log := c.log()
	errorsBefore := log.errors
	at := c.atLine()
	if len(fields) != c.numCols {
		log.error(at, "Expected %d columns based on header, found %d", c.numCols, len(fields))
	}
	if len(fields) != 4 {
		log.error(at.because(fmt.Sprintf("<%d columns>", len(fields))), "Lines in cancer type files must have these 4 columns, in order: [%s]", strings.Join(cancerTypeCols, ", "))
		return
	}
	data := fieldStrings(fields)
	p := c.v.portal
	typ := strip(strings.ToLower(data[0]))
	for i, name := range cancerTypeCols {
		v := strip(data[i])
		a := at.colAt(i + 1).because(v)
		switch {
		case v == "":
			log.error(a, "Blank value in '%s' column", name)
		case name == "color":
			if !cssColors[strings.ToLower(v)] {
				log.error(a, "Color field is not a CSS3 color keyword, see the table on https://en.wikipedia.org/wiki/Web_colors#X11_color_names")
			}
		case name == "parent_type_of_cancer":
			parent := strings.ToLower(v)
			if parent != "tissue" && p.CancerTypes != nil && !p.CancerTypes[parent] && !contains(c.defined, parent) {
				log.error(a, "Unknown parent for cancer type '%s'", typ)
			}
		}
	}
	if contains(c.defined, typ) {
		log.error(at.because(typ), "Cancer type defined a second time in this file")
	}
	if info, known := p.cancerTypeInfo[typ]; p.CancerTypes != nil && known {
		if short, ok := info["short_name"]; ok {
			if s := pythonStr(short); strings.ToLower(s) != typ {
				log.error(at, "Attempting to validate against invalid cancer type in portal: short name '%s' does not match id '%s'", s, typ)
				return
			}
		}
		for i, name := range cancerTypeCols {
			v := data[i]
			if name == "parent_type_of_cancer" {
				v = strings.ToLower(v)
			}
			want, ok := info[name]
			if !ok {
				continue
			}
			if s, isStr := want.(string); !isStr || s != v {
				log.error(at.colAt(i+1).because(v), "'%s' field of cancer type '%s' does not match the portal, '%s' expected", name, typ, pythonStr(want))
			}
		}
	} else if p.CancerTypes != nil {
		log.info(at.because(typ), "New disease type will be added to the portal")
	}
	if log.errors == errorsBefore {
		c.defined = append(c.defined, typ)
	}
}
