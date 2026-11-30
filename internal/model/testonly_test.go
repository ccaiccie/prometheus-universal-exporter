package model

// add adds metrics[i]. When the series was seen already, it reports so, and
// whether either of the two has a label with an empty value.
func (s *seriesSet) add(i int) (duplicate, empty bool) {
	var labels uint64
	for k, v := range s.metrics[i].Labels {
		if v != "" {
			labels += s.labelHash(k, v)
		}
	}
	return s.addHashed(i, labels)
}
