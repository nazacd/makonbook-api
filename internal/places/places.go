// Package places is where each of HolliHop's offices belongs in the
// statistics (spec 38.5): the Online department; an offline branch, in a
// region; or left out of every figure. The school statistics (spec 38) and
// the SAT results (spec 37) narrow their figures by it.
package places

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/nazacd/makonbook-api/internal/places/placesdb"
)

// Departments.
const (
	Online   = "online"
	Offline  = "offline"
	Excluded = "excluded" // left out of every figure
)

var ErrNotFound = errors.New("places: not found")

// InputError is a request the admin panel shouldn't have sent.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// Region is a city or area with offline branches.
type Region struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Office is one of HolliHop's offices and its place.
type Office struct {
	ID         int32  `json:"id"`
	Name       string `json:"name"`
	Department string `json:"department"`
	RegionID   *int32 `json:"region_id"`
	// Placed: someone placed it (or the migration did, by its name). One
	// not placed counts as an offline branch with no region.
	Placed bool   `json:"placed"`
	SetBy  string `json:"set_by"`
}

// Places is every office's place, read once for a page.
type Places struct {
	regions []Region
	offices map[int32]Office
}

// New is places from what is known (for tests, and the zero places).
func New(regions []Region, offices []Office) *Places {
	p := &Places{regions: regions, offices: map[int32]Office{}}
	for _, o := range offices {
		p.offices[o.ID] = o
	}
	return p
}

// Load reads the places.
func Load(ctx context.Context, q db.DBTX) (*Places, error) {
	qs := db.New(q)
	regions, err := qs.Regions(ctx)
	if err != nil {
		return nil, err
	}
	placed, err := qs.Placed(ctx)
	if err != nil {
		return nil, err
	}
	offices, err := qs.Offices(ctx)
	if err != nil {
		return nil, err
	}
	p := &Places{offices: map[int32]Office{}}
	for _, r := range regions {
		p.regions = append(p.regions, Region{ID: r.ID, Name: r.Name})
	}
	for _, o := range offices {
		if o.ID != 0 {
			p.offices[o.ID] = Office{ID: o.ID, Name: o.Name, Department: Offline}
		}
	}
	for _, o := range placed {
		p.offices[o.OfficeID] = Office{ID: o.OfficeID, Name: o.Name, Department: o.Department, RegionID: ptr(o.RegionID),
			Placed: true, SetBy: o.SetBy}
	}
	return p, nil
}

func ptr(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	x := v.Int32
	return &x
}

// Dept is an office's department ("" for no office).
func (p *Places) Dept(office int32) string {
	if office == 0 {
		return ""
	}
	if p != nil {
		if o, ok := p.offices[office]; ok {
			return o.Department
		}
	}
	return Offline
}

// Region is an offline branch's region (0: none yet).
func (p *Places) Region(office int32) int32 {
	if p != nil {
		if o, ok := p.offices[office]; ok && o.RegionID != nil && o.Department == Offline {
			return *o.RegionID
		}
	}
	return 0
}

// Excluded says whether an office is left out of every figure.
func (p *Places) Excluded(office int32) bool { return p.Dept(office) == Excluded }

// Name is an office's name as known here ("" when unknown).
func (p *Places) Name(office int32) string {
	if p != nil {
		return p.offices[office].Name
	}
	return ""
}

// Online is the office of the Online department (the lowest id if several),
// 0 when none is placed there.
func (p *Places) Online() (int32, string) {
	var id int32
	if p == nil {
		return 0, ""
	}
	for _, o := range p.offices {
		if o.Department == Online && (id == 0 || o.ID < id) {
			id = o.ID
		}
	}
	return id, p.offices[id].Name
}

// Filter is the place a page is narrowed to: every department (zero), the
// Online department, the offline branches, a region's, or one office.
type Filter struct {
	Dept   string `json:"dept"` // "", online or offline
	Region int32  `json:"region"`
	Office int32  `json:"office"`
}

// All is the whole school (every department, the offices left out aside).
func (f Filter) All() bool { return f == Filter{} }

// Match says whether a figure of an office belongs in the place. An office
// left out never does; an unknown office (0) only in the whole school.
func (p *Places) Match(f Filter, office int32) bool {
	if office != 0 && p.Excluded(office) {
		return false
	}
	switch {
	case f.All():
		return true
	case office == 0:
		return false
	case f.Office != 0:
		return office == f.Office
	case f.Dept == Online:
		return p.Dept(office) == Online
	}
	return p.Dept(office) == Offline && (f.Region == 0 || p.Region(office) == f.Region)
}

// Normalize checks a filter and fills it in: an office says its department
// and region, a region its department; the Online department has no region.
func (p *Places) Normalize(f Filter) (Filter, error) {
	switch f.Dept {
	case "", Online, Offline:
	case "all":
		f.Dept = ""
	default:
		return Filter{}, &InputError{"dept is online or offline"}
	}
	if f.Office < 0 || f.Region < 0 {
		return Filter{}, &InputError{"region and office are ids"}
	}
	if f.Office != 0 {
		if p.Excluded(f.Office) {
			return Filter{}, &InputError{"that office is left out of the statistics"}
		}
		return Filter{Dept: p.Dept(f.Office), Region: p.Region(f.Office), Office: f.Office}, nil
	}
	if f.Dept == Online {
		return Filter{Dept: Online}, nil
	}
	if f.Region != 0 {
		if !p.hasRegion(f.Region) {
			return Filter{}, &InputError{"no such region"}
		}
		f.Dept = Offline
	}
	return f, nil
}

func (p *Places) hasRegion(id int32) bool {
	if p == nil {
		return false
	}
	for _, r := range p.regions {
		if r.ID == id {
			return true
		}
	}
	return false
}

// ParseFilter reads a filter from a page's address: dept (online or
// offline), region and office (ids). Normalize checks it against the places.
func ParseFilter(q url.Values) (Filter, error) {
	f := Filter{Dept: q.Get("dept")}
	for _, v := range []struct {
		name string
		to   *int32
	}{{"region", &f.Region}, {"office", &f.Office}} {
		if s := q.Get(v.name); s != "" {
			n, err := strconv.ParseInt(s, 10, 32)
			if err != nil || n < 0 {
				return Filter{}, &InputError{v.name + " is an id"}
			}
			*v.to = int32(n)
		}
	}
	return f, nil
}

// Options are the places a page can be narrowed to, for its filter.
type Options struct {
	Online   []Branch       `json:"online"`   // the Online department's offices (usually one)
	Regions  []RegionOption `json:"regions"`  // the regions, each with its branches
	Unplaced []Branch       `json:"unplaced"` // offline offices nobody gave a region yet
}

type Branch struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

type RegionOption struct {
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	Branches []Branch `json:"branches"`
}

// Options lists the places. seen, when given, keeps the offices a page has
// figures for (with their names, which win over the ones known here); a
// region stays even with none.
func (p *Places) Options(seen map[int32]string) Options {
	out := Options{Online: []Branch{}, Regions: []RegionOption{}, Unplaced: []Branch{}}
	names := map[int32]string{}
	if p != nil {
		for id, o := range p.offices {
			if seen == nil {
				names[id] = o.Name
			}
		}
	}
	for id, n := range seen {
		if id != 0 {
			names[id] = n
		}
	}
	at := map[int32]int{}
	if p != nil {
		for _, r := range p.regions {
			at[r.ID] = len(out.Regions)
			out.Regions = append(out.Regions, RegionOption{ID: r.ID, Name: r.Name, Branches: []Branch{}})
		}
	}
	for id, n := range names {
		if n == "" {
			n = p.Name(id)
		}
		if n == "" {
			n = fmt.Sprintf("Office %d", id)
		}
		b := Branch{ID: id, Name: n}
		switch p.Dept(id) {
		case Online:
			out.Online = append(out.Online, b)
		case Offline:
			if i, ok := at[p.Region(id)]; ok {
				out.Regions[i].Branches = append(out.Regions[i].Branches, b)
			} else {
				out.Unplaced = append(out.Unplaced, b)
			}
		}
	}
	byName := func(list []Branch) {
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	}
	byName(out.Online)
	byName(out.Unplaced)
	for _, r := range out.Regions {
		byName(r.Branches)
	}
	return out
}

// Source is offices seen elsewhere (HolliHop's groups, the SAT credits),
// by id with their names, for the list of offices to place. It answers what
// it has: nothing yet is no error.
type Source func(ctx context.Context) (map[int32]string, error)

// Service keeps the places.
type Service struct {
	pool *pgxpool.Pool

	mu      sync.Mutex
	sources []Source
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// AddSource adds offices seen elsewhere to the list.
func (s *Service) AddSource(src Source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sources = append(s.sources, src)
}

// Load reads the places.
func (s *Service) Load(ctx context.Context) (*Places, error) { return Load(ctx, s.pool) }

// Listing is the Branches page: the regions with how many branches each
// has, and every office known with its place.
type Listing struct {
	Regions []RegionView `json:"regions"`
	Offices []Office     `json:"offices"`
}

type RegionView struct {
	Region
	Branches int `json:"branches"`
}

// List is every office known (HolliHop's offices, the ones placed, and those
// the sources have seen) with its place.
func (s *Service) List(ctx context.Context) (Listing, error) {
	p, err := s.Load(ctx)
	if err != nil {
		return Listing{}, err
	}
	all := map[int32]Office{}
	for id, o := range p.offices {
		all[id] = o
	}
	s.mu.Lock()
	sources := append([]Source(nil), s.sources...)
	s.mu.Unlock()
	for _, src := range sources {
		seen, err := src(ctx)
		if err != nil {
			return Listing{}, err
		}
		for id, name := range seen {
			if id == 0 {
				continue
			}
			o, ok := all[id]
			if !ok {
				o = Office{ID: id, Department: Offline}
			}
			if o.Name == "" {
				o.Name = strings.TrimSpace(name)
			}
			all[id] = o
		}
	}
	out := Listing{Regions: []RegionView{}, Offices: []Office{}}
	count := map[int32]int{}
	for _, o := range all {
		if o.Name == "" {
			o.Name = fmt.Sprintf("Office %d", o.ID)
		}
		if o.RegionID != nil && o.Department == Offline {
			count[*o.RegionID]++
		}
		out.Offices = append(out.Offices, o)
	}
	for _, r := range p.regions {
		out.Regions = append(out.Regions, RegionView{Region: r, Branches: count[r.ID]})
	}
	sort.Slice(out.Offices, func(i, j int) bool {
		a, b := out.Offices[i], out.Offices[j]
		if a.Placed != b.Placed {
			return !a.Placed // the ones to place first
		}
		if !strings.EqualFold(a.Name, b.Name) {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		return a.ID < b.ID
	})
	return out, nil
}

// PlaceOffice puts an office in a department, and an offline one in a
// region (0: none yet).
func (s *Service) PlaceOffice(ctx context.Context, id int32, dept string, region int32, by string) (Listing, error) {
	if id <= 0 {
		return Listing{}, ErrNotFound
	}
	switch dept {
	case Online, Offline, Excluded:
	default:
		return Listing{}, &InputError{"the department is online, offline or excluded"}
	}
	if dept != Offline {
		region = 0
	}
	list, err := s.List(ctx)
	if err != nil {
		return Listing{}, err
	}
	name := ""
	for _, o := range list.Offices {
		if o.ID == id {
			name = o.Name
		}
	}
	if name == "" {
		return Listing{}, ErrNotFound
	}
	if region != 0 {
		ok := false
		for _, r := range list.Regions {
			ok = ok || r.ID == region
		}
		if !ok {
			return Listing{}, &InputError{"no such region"}
		}
	}
	err = db.New(s.pool).PlaceOffice(ctx, db.PlaceOfficeParams{OfficeID: id, Name: name, Department: dept,
		RegionID: pgtype.Int4{Int32: region, Valid: region != 0}, SetBy: by})
	if err != nil {
		return Listing{}, err
	}
	return s.List(ctx)
}

// regionName checks a region's name.
func regionName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > 60 {
		return "", &InputError{"a region's name is 1 to 60 characters"}
	}
	return name, nil
}

func taken(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// AddRegion adds a region, after the others.
func (s *Service) AddRegion(ctx context.Context, name string) (Listing, error) {
	name, err := regionName(name)
	if err != nil {
		return Listing{}, err
	}
	if _, err := db.New(s.pool).AddRegion(ctx, name); taken(err) {
		return Listing{}, &InputError{"there is a region with that name"}
	} else if err != nil {
		return Listing{}, err
	}
	return s.List(ctx)
}

// RenameRegion renames a region.
func (s *Service) RenameRegion(ctx context.Context, id int32, name string) (Listing, error) {
	name, err := regionName(name)
	if err != nil {
		return Listing{}, err
	}
	n, err := db.New(s.pool).RenameRegion(ctx, db.RenameRegionParams{ID: id, Name: name})
	switch {
	case taken(err):
		return Listing{}, &InputError{"there is a region with that name"}
	case err != nil:
		return Listing{}, err
	case n == 0:
		return Listing{}, ErrNotFound
	}
	return s.List(ctx)
}

// DeleteRegion removes a region with no branches.
func (s *Service) DeleteRegion(ctx context.Context, id int32) (Listing, error) {
	q := db.New(s.pool)
	n, err := q.RegionOffices(ctx, pgtype.Int4{Int32: id, Valid: true})
	if err != nil {
		return Listing{}, err
	}
	if n > 0 {
		return Listing{}, &InputError{"move the region's branches to another region first"}
	}
	gone, err := q.DeleteRegion(ctx, id)
	if err != nil {
		return Listing{}, err
	}
	if gone == 0 {
		return Listing{}, ErrNotFound
	}
	return s.List(ctx)
}
