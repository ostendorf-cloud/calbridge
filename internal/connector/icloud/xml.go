// SPDX-License-Identifier: Elastic-2.0

package icloud

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// The XML names of the CalDAV requests. Every body is a constant or built from values the
// package checked, so no text of a person reaches a request body unescaped.
const (
	propfindPrincipal = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop><d:current-user-principal/></d:prop></d:propfind>`

	propfindHome = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><c:calendar-home-set/></d:prop></d:propfind>`

	propfindCalendars = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:cs="http://calendarserver.org/ns/" xmlns:a="http://apple.com/ns/ical/">
<d:prop><d:displayname/><a:calendar-color/><d:resourcetype/><c:supported-calendar-component-set/><cs:getctag/><d:sync-token/><d:current-user-privilege-set/></d:prop>
</d:propfind>`

	propfindState = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/"><d:prop><cs:getctag/><d:sync-token/></d:prop></d:propfind>`
)

// syncCollectionBody asks for the changes since token (RFC 6578). The token is the one the
// server gave: it is escaped as text.
func syncCollectionBody(token string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<d:sync-collection xmlns:d="DAV:"><d:sync-token>`)
	_ = xml.EscapeText(&b, []byte(token))
	b.WriteString(`</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`)
	return b.Bytes()
}

// calendarQueryBody asks for every VEVENT that overlaps the range, with its data. start and end
// are UTC times in the basic format of RFC 5545.
func calendarQueryBody(start, end string) []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>
<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/><c:calendar-data/></d:prop>
<c:filter><c:comp-filter name="VCALENDAR"><c:comp-filter name="VEVENT"><c:time-range start="` + start + `" end="` + end + `"/></c:comp-filter></c:comp-filter></c:filter>
</c:calendar-query>`)
}

// multigetBody asks for the data of the given resources. The hrefs are escaped as text.
func multigetBody(hrefs []string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<c:calendar-multiget xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/><c:calendar-data/></d:prop>`)
	for _, h := range hrefs {
		b.WriteString("<d:href>")
		_ = xml.EscapeText(&b, []byte(h))
		b.WriteString("</d:href>")
	}
	b.WriteString(`</c:calendar-multiget>`)
	return b.Bytes()
}

type multistatus struct {
	XMLName   xml.Name     `xml:"DAV: multistatus"`
	Responses []msResponse `xml:"DAV: response"`
	SyncToken string       `xml:"DAV: sync-token"`
}

type msResponse struct {
	Hrefs     []string   `xml:"DAV: href"`
	Status    string     `xml:"DAV: status"`
	Propstats []propstat `xml:"DAV: propstat"`
}

type propstat struct {
	Status string `xml:"DAV: status"`
	Prop   prop   `xml:"DAV: prop"`
}

type href struct {
	Href string `xml:"DAV: href"`
}

type prop struct {
	DisplayName  string `xml:"DAV: displayname"`
	ResourceType struct {
		XMLName  xml.Name
		Calendar *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	} `xml:"DAV: resourcetype"`
	Principal    href         `xml:"DAV: current-user-principal"`
	Home         href         `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	SupportedSet compSet      `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	Color        string       `xml:"http://apple.com/ns/ical/ calendar-color"`
	CTag         string       `xml:"http://calendarserver.org/ns/ getctag"`
	SyncToken    string       `xml:"DAV: sync-token"`
	ETag         string       `xml:"DAV: getetag"`
	CalendarData string       `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	PrivilegeSet privilegeSet `xml:"DAV: current-user-privilege-set"`
}

type compSet struct {
	Comps []struct {
		Name string `xml:"name,attr"`
	} `xml:"urn:ietf:params:xml:ns:caldav comp"`
}

type privilegeSet struct {
	Privileges []struct {
		Inner []struct {
			XMLName xml.Name
		} `xml:",any"`
	} `xml:"DAV: privilege"`
}

// parseMultistatus reads a 207 answer. The decoder takes no external entity and the caller
// bounds the size of the body.
func parseMultistatus(body []byte) (multistatus, error) {
	var ms multistatus
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = true
	if err := dec.Decode(&ms); err != nil {
		return multistatus{}, fmt.Errorf("icloud: not a multistatus answer")
	}
	return ms, nil
}

// statusCode reads the code of a status line such as "HTTP/1.1 404 Not Found". It returns 0
// for anything else.
func statusCode(line string) int {
	f := strings.Fields(line)
	if len(f) < 2 {
		return 0
	}
	n, err := strconv.Atoi(f[1])
	if err != nil {
		return 0
	}
	return n
}

// okProp merges the properties of the propstats that succeeded.
func (r msResponse) okProp() prop {
	var out prop
	for _, ps := range r.Propstats {
		if c := statusCode(ps.Status); c != 0 && (c < 200 || c > 299) {
			continue
		}
		p := ps.Prop
		if p.DisplayName != "" {
			out.DisplayName = p.DisplayName
		}
		if p.ResourceType.XMLName.Local != "" && statusCode(ps.Status) != 0 {
			out.ResourceType = p.ResourceType
		}
		if p.Principal.Href != "" {
			out.Principal = p.Principal
		}
		if p.Home.Href != "" {
			out.Home = p.Home
		}
		if len(p.SupportedSet.Comps) > 0 {
			out.SupportedSet = p.SupportedSet
		}
		if p.Color != "" {
			out.Color = p.Color
		}
		if p.CTag != "" {
			out.CTag = p.CTag
		}
		if p.SyncToken != "" {
			out.SyncToken = p.SyncToken
		}
		if p.ETag != "" {
			out.ETag = p.ETag
		}
		if p.CalendarData != "" {
			out.CalendarData = p.CalendarData
		}
		if len(p.PrivilegeSet.Privileges) > 0 {
			out.PrivilegeSet = p.PrivilegeSet
		}
	}
	return out
}

func (r msResponse) href() string {
	if len(r.Hrefs) == 0 {
		return ""
	}
	return strings.TrimSpace(r.Hrefs[0])
}

// privileges returns the names of the privileges the account has on a resource.
func (p prop) privileges() map[string]bool {
	out := map[string]bool{}
	for _, pr := range p.PrivilegeSet.Privileges {
		for _, in := range pr.Inner {
			out[in.XMLName.Local] = true
		}
	}
	return out
}
