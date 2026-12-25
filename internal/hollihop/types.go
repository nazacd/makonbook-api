package hollihop

import "strings"

// Only the fields MakonBook uses are decoded; everything else HolliHop sends
// (emails, birthdays, notes, the parents' names and emails…) is ignored on
// purpose (spec 16, data minimisation). Of a student's contact persons
// (parents), only their numbers and "who is" are read, for the homework
// alerts (spec 12.5; the owner's agreement, 24 December). The cards' dates
// and where a student heard of the school are for the school's statistics
// (spec 38), never shown per person.
//
// Dates come as "2006-01-02" and times as "15:04"; absent dates mean
// "open-ended" and are decoded as "". Ids are int32 to match the database;
// a value that doesn't fit fails decoding instead of wrapping silently.

// Teacher is one row of GetTeachers.
type Teacher struct {
	ID        int32  `json:"Id"`
	FirstName string `json:"FirstName"`
	LastName  string `json:"LastName"`
	Mobile    string `json:"Mobile"`
	Fired     bool   `json:"Fired"`
	Created   string `json:"Created"` // when the card was made, "2006-01-02T15:04:05"
}

// EdUnit is one row of GetEdUnits: a group, or a one-to-one "group".
type EdUnit struct {
	ID                  int32          `json:"Id"`
	Name                string         `json:"Name"`
	Type                string         `json:"Type"`
	Discipline          string         `json:"Discipline"`
	Level               string         `json:"Level"`
	LearningType        string         `json:"LearningType"`
	OfficeOrCompanyID   int32          `json:"OfficeOrCompanyId"`
	OfficeOrCompanyName string         `json:"OfficeOrCompanyName"`
	OfficeTimeZone      string         `json:"OfficeTimeZone"` // e.g. "+05:00"
	ScheduleItems       []ScheduleItem `json:"ScheduleItems"`
}

// ScheduleItem is a recurring lesson slot of an EdUnit. Teachers are attached
// here, not to the EdUnit.
type ScheduleItem struct {
	ID            int32   `json:"Id"`
	BeginDate     string  `json:"BeginDate"`
	EndDate       string  `json:"EndDate"`
	BeginTime     string  `json:"BeginTime"`
	EndTime       string  `json:"EndTime"`
	Weekdays      int16   `json:"Weekdays"` // bit set: Mon=1, Tue=2, … Sun=64
	ClassroomName string  `json:"ClassroomName"`
	TeacherIDs    []int32 `json:"TeacherIds"`
}

// Student is one row of GetStudents. ClientID, not ID, is the key other
// methods (enrollments, attendance) refer to.
type Student struct {
	ID                  int32    `json:"Id"`
	ClientID            int32    `json:"ClientId"`
	FirstName           string   `json:"FirstName"`
	LastName            string   `json:"LastName"`
	Mobile              string   `json:"Mobile"`
	StatusID            int32    `json:"StatusId"` // 0 when HolliHop sends none
	OfficesAndCompanies []Office `json:"OfficesAndCompanies"`
	// Created is when the card was made and Updated when its status,
	// contacts or assignees last changed ("2006-01-02T15:04:05").
	Created       string   `json:"Created"`
	Updated       string   `json:"Updated"`
	AdSource      string   `json:"AdSource"` // how they heard of the school, as typed
	LearningTypes []string `json:"LearningTypes"`
	// Agents are the student's contact persons (parents), in HolliHop's
	// order; nil when HolliHop sent no Agents field at all (or null), which
	// is not the same as sending an empty list.
	Agents *[]Agent `json:"Agents"`
}

// Agent is a contact person of a student in GetStudents (HolliHop also
// sends their names, email, birthday, work and whether they pay: never
// decoded). WhoIs is free text: "Мама", "Otasi"…
type Agent struct {
	WhoIs  string `json:"WhoIs"`
	Mobile string `json:"Mobile"`
	Phone  string `json:"Phone"`
	// UseMobileBySystem: the office lets the system write to Mobile (nil:
	// HolliHop didn't say).
	UseMobileBySystem Flag `json:"UseMobileBySystem"`
}

// Flag is a yes or no that may be missing. A form of it we don't know reads
// as missing: one odd flag must not fail the whole list.
type Flag struct{ Bool, Valid bool }

// UnmarshalJSON reads true, false and their quoted forms.
func (f *Flag) UnmarshalJSON(b []byte) error {
	switch strings.ToLower(strings.Trim(string(b), `"`)) {
	case "true", "1":
		*f = Flag{Bool: true, Valid: true}
	case "false", "0":
		*f = Flag{Valid: true}
	default:
		*f = Flag{}
	}
	return nil
}

type Office struct {
	ID   int32  `json:"Id"`
	Name string `json:"Name"`
}

// Lead is one row of GetLeads: someone who got in touch, in HolliHop's CRM.
// Only what the school statistics count is decoded (spec 38).
type Lead struct {
	ID                  int32    `json:"Id"`
	Created             string   `json:"Created"` // "2006-01-02T15:04:05", UTC
	StatusID            int32    `json:"StatusId"`
	Status              string   `json:"Status"`
	OfficesAndCompanies []Office `json:"OfficesAndCompanies"`
}

// LeadStatus is one of the CRM's lead statuses. Type is regular (still being
// worked on), successful, unsuccessful or pending (put off).
type LeadStatus struct {
	ID   int32  `json:"Id"`
	Name string `json:"Name"`
	Type string `json:"Type"`
}

// EdUnitStudent is one row of GetEdUnitStudents: a student's membership of an
// EdUnit over a date range.
type EdUnitStudent struct {
	EdUnitID        int32  `json:"EdUnitId"`
	StudentClientID int32  `json:"StudentClientId"`
	BeginDate       string `json:"BeginDate"`
	EndDate         string `json:"EndDate"`
	Weekdays        int16  `json:"Weekdays"`
	Status          string `json:"Status"`
}

// EdUnitDays is one row of GetEdUnits with queryDays: a group's lesson days in
// the requested range.
type EdUnitDays struct {
	ID   int32       `json:"Id"`
	Days []LessonDay `json:"Days"`
}

// LessonDay is one lesson of an EdUnit. Its times and teachers come from the
// schedule items it names.
type LessonDay struct {
	Date            string  `json:"Date"`
	Minutes         float64 `json:"Minutes"`
	Pass            bool    `json:"Pass"` // the lesson was called off
	ScheduleItemIDs []int32 `json:"ScheduleItemIds"`
}

// EdUnitStudentDays is one row of GetEdUnitStudents with queryDays: a
// student's lesson days in one EdUnit within the requested range.
type EdUnitStudentDays struct {
	EdUnitID        int32        `json:"EdUnitId"`
	StudentClientID int32        `json:"StudentClientId"`
	Days            []StudentDay `json:"Days"`
}

// StudentDay is one lesson day of a student. A day nobody marked counts as
// attended in HolliHop (Pass false).
type StudentDay struct {
	Date string `json:"Date"`
	Pass bool   `json:"Pass"` // true = absent
}

// Member is who a HolliHop login belongs to (GetMemberAuthKey). The auth
// key HolliHop also returns is deliberately not decoded: MakonBook never
// keeps or uses a person's HolliHop key.
type Member struct {
	ID        int32  `json:"Id"`
	Type      string `json:"Type"` // Employee, Teacher, Student, CompanyMember
	FirstName string `json:"FirstName"`
	LastName  string `json:"LastName"`
}

// Employee is one row of GetEmployees (staff other than teachers).
type Employee struct {
	ID        int32    `json:"Id"`
	FirstName string   `json:"FirstName"`
	LastName  string   `json:"LastName"`
	Position  string   `json:"Position"`
	Mobile    string   `json:"Mobile"`
	Fired     bool     `json:"Fired"`
	Offices   []Office `json:"Offices"`
}
