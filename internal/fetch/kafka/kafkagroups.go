package kafka

import (
	"fmt"
	"slices"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// consumerGroups asks a coordinator, by ConsumerGroupDescribe v0 (Kafka 3.7
// on), the state and members of the groups at indexes that DescribeGroups
// described as dead or did not find, which are those of Kafka 4's consumer
// protocol (KIP-848). A group it does not find either is one of the
// classic protocol that is gone, and keeps what DescribeGroups said.
func consumerGroups(conn *kafkaConn, groups []kafkaGroupDoc, indexes []int, chosen map[string]bool) error {
	w := kafkaWriter{}
	w.compactArray(len(indexes))
	at := map[string]int{}
	for _, i := range indexes {
		w.compactString(groups[i].Group)
		at[groups[i].Group] = i
	}
	w.bool(false) // include_authorized_operations
	w.noTags()
	r, err := conn.roundTrip(kafkaConsumerGroupDescribe, kafkaConsumerGroupDescribe.version, w.b)
	if err != nil {
		return err
	}
	r.int32() // throttle_time_ms
	for n := r.compactArray(20); n > 0; n-- {
		code := r.int16()
		said, _ := r.compactNullableString()
		name, state := r.compactString(), r.compactString()
		r.int32()         // group_epoch
		r.int32()         // assignment_epoch
		r.compactString() // assignor_name
		members := r.compactArray(30)
		assigned := kafkaAssigned{}
		for range members {
			r.compactString()         // member_id
			r.compactNullableString() // instance_id
			r.compactNullableString() // rack_id
			r.int32()                 // member_epoch
			r.compactString()         // client_id
			r.compactString()         // client_host
			for t := r.compactArray(1); t > 0; t-- {
				r.compactString() // subscribed_topic_names
			}
			r.compactNullableString() // subscribed_topic_regex
			member := map[string]int{}
			for target := range 2 { // assignment, target_assignment
				for t := r.compactArray(19); t > 0; t-- {
					r.take(16) // topic_id
					topic := r.compactString()
					partitions := r.compactArray(4)
					for range partitions {
						r.int32()
					}
					if target == 0 {
						member[topic] += partitions
					}
					r.skipTags()
				}
				r.skipTags()
			}
			assigned.add(member)
			r.skipTags()
		}
		r.int32() // authorized_operations
		r.skipTags()
		i, ok := at[name]
		if !ok || r.err != nil || code == 69 { // GROUP_ID_NOT_FOUND: not of the consumer protocol
			continue
		}
		g := &groups[i]
		g.GroupProtocol, g.State, g.Members, g.Assignments, g.Error = "consumer", nil, nil, nil, ""
		if code != 0 {
			if said == "" {
				said = kafkaError(code)
			}
			g.Error = fmt.Sprintf("describing group %q: %s", name, fetch.BrokerSaid(said))
			continue
		}
		g.State, g.Members, g.Assignments = &state, &members, assigned.of(chosen)
	}
	r.skipTags()
	return conn.decoded(kafkaConsumerGroupDescribe, r)
}

// kafkaAssigned is what a group's members are given, by topic: how many
// members, and how many partitions in all.
type kafkaAssigned map[string]*kafkaAssignmentDoc

// add takes a member's assignment: its partitions, by topic.
func (a kafkaAssigned) add(member map[string]int) {
	for topic, partitions := range member {
		if partitions == 0 {
			continue
		}
		d := a[topic]
		if d == nil {
			d = &kafkaAssignmentDoc{Topic: topic}
			a[topic] = d
		}
		d.Members++
		d.Partitions += partitions
	}
}

// classic takes a member's assignment as a group of the classic protocol
// with consumers writes it, the consumer protocol's: its version, then each
// topic and its partitions, then what the assignor adds, which is not read.
// One that does not read so, as another assignor may write, is passed
// over.
func (a kafkaAssigned) classic(raw []byte) {
	if len(raw) == 0 {
		return
	}
	r := kafkaReader{b: raw}
	r.int16() // version
	member := map[string]int{}
	for n := r.array(6); n > 0; n-- {
		topic := r.string()
		partitions := r.array(4)
		for range partitions {
			r.int32()
		}
		member[topic] += partitions
	}
	if r.err == nil {
		a.add(member)
	}
}

// of is the assignments of the chosen topics, by name.
func (a kafkaAssigned) of(chosen map[string]bool) []kafkaAssignmentDoc {
	out := []kafkaAssignmentDoc{}
	for topic, d := range a {
		if chosen[topic] {
			out = append(out, *d)
		}
	}
	slices.SortFunc(out, func(x, y kafkaAssignmentDoc) int { return strings.Compare(x.Topic, y.Topic) })
	return out
}
