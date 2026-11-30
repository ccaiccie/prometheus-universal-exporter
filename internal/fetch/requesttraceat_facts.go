package fetch

// Facts adds facts to those of the request (TraceFacts), for the types that
// tell facts of requests recorded at their own places: icmp, ntp and tcp's ports.
func (a TracedAt) Facts(facts ...TraceFact) {
	a.edit(func(r *TracedRequest) { r.Facts = append(r.Facts, facts...) })
}
