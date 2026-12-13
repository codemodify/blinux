package settings

import (
	"fmt"
	"maps"
	"slices"
)

// Setup is a machine's settings saved to a file. It holds no passwords, and
// nothing that identifies the machine.
type Setup struct {
	Format int `json:"format"`
	// Areas, sections, records and fields by ID. A section that is not a list
	// has one record, named "".
	Areas map[string]map[string]map[string]Values `json:"areas"`
}

// Export saves the sections marked for it.
func Export(areas []Area) Setup {
	setup := Setup{Format: 1, Areas: map[string]map[string]map[string]Values{}}
	for _, a := range areas {
		for _, s := range a.Sections {
			if !s.Export || len(s.Records) == 0 {
				continue
			}
			records := map[string]Values{}
			for _, r := range s.Records {
				records[r.Key] = settable(s.Fields, r.Values)
			}
			if setup.Areas[a.ID] == nil {
				setup.Areas[a.ID] = map[string]map[string]Values{}
			}
			setup.Areas[a.ID][s.ID] = records
		}
	}
	return setup
}

func settable(fields []Field, values Values) Values {
	out := Values{}
	for _, f := range fields {
		if v, ok := values[f.ID]; ok && !f.ReadOnly && f.Kind != Secret {
			out[f.ID] = v
		}
	}
	return out
}

// Import returns the requests that bring a machine to a saved setup, and notes
// about what it can not do. Records that only the machine has are left alone.
func Import(setup Setup, areas []Area) (requests []Request, notes []string, err error) {
	if setup.Format != 1 {
		return nil, nil, fmt.Errorf("this saved setup has format %d; this version reads format 1", setup.Format)
	}
	for _, areaID := range slices.Sorted(maps.Keys(setup.Areas)) {
		i := slices.IndexFunc(areas, func(a Area) bool { return a.ID == areaID })
		if i < 0 {
			notes = append(notes, fmt.Sprintf("this machine has no %q settings", areaID))
			continue
		}
		for _, sectionID := range slices.Sorted(maps.Keys(setup.Areas[areaID])) {
			s, ok := areas[i].Section(sectionID)
			if !ok || !s.Export {
				notes = append(notes, fmt.Sprintf("this machine has no %s/%s settings", areaID, sectionID))
				continue
			}
			for _, key := range slices.Sorted(maps.Keys(setup.Areas[areaID][sectionID])) {
				want := setup.Areas[areaID][sectionID][key]
				request := Request{Area: areaID, Section: sectionID, Key: key, Values: Values{}}
				record, ok := s.Record(key)
				if !ok {
					add, can := s.Action("", s.Add)
					if !s.List || !can {
						notes = append(notes, fmt.Sprintf("%s/%s/%s does not exist here", areaID, sectionID, key))
						continue
					}
					request.Key, request.Action = "", add.ID
					for _, f := range add.Fields {
						if v, ok := want[f.ID]; ok {
							request.Values[f.ID] = v
						}
					}
					request.Values[s.KeyField] = key
					requests = append(requests, request)
					continue
				}
				for id, v := range want {
					if record.Values[id] != v {
						request.Values[id] = v
					}
				}
				if len(request.Values) > 0 {
					requests = append(requests, request)
				}
			}
		}
	}
	return requests, notes, nil
}
