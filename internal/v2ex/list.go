// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package v2ex

const TopicsPerPage = 20

type TopicList struct {
	Page, Pages, Total int
	Intro              []IntroPart
	Topics             []ListTopic
}

type IntroPart struct {
	Text string
	Bold bool
}

type ListTopic struct {
	ID        int64
	Title     string
	Member    Member
	Active    int64
	LastReply string
	Replies   int
}

func (l TopicList) First() int { return (l.Page-1)*TopicsPerPage + 1 }
func (l TopicList) Last() int  { return l.First() + len(l.Topics) - 1 }
