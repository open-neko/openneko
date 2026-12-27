package webfront

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
)

const (
	homeLineMax     = 240
	homeLineWait    = 90 * time.Second
	homeReportMax   = 600
	homeMessages    = 6
	homeMessageMax  = 300
	homeLineTimeout = 60 * time.Second
)

var homeLineProgram = llm.Program{
	Signature: `person?:string "the first name of the person", clock:string "the weekday, the date and the hour of the person", coworkers:string "one block for each coworker: its name, its state and its latest report", personMessages?:string "the latest messages of the person, newest first, each with its time" -> line:string "one or two short sentences, at most 140 characters"`,
	Instruction: `You are a coworker of this person. You write the one line that the person reads when they open OpenNeko, under a greeting that already carries their name.
Say one thing: the one that matters most to the person now, as you would say it across a desk. Take it in this order: a decision that waits for them, then a report that asks for their word and has no answer yet, then what a coworker found since they last looked, then a run that failed. Name the coworker and give the one fact that carries it, with the number as the coworker gave it. The person opens the chat of that coworker for the rest.
A coworker that asked for the word of the person waits for the person until they answer. Say that nothing needs the person only when no coworker waits for a decision or for their word; then say it in a few plain words, and add one piece of good news when the coworkers have one.
Match the person and the hour. Their latest messages show their mood; stay in it with them. Late at night and before the work day, be brief and quiet, and say what can wait until the morning. After bad news, name the step that is ready. On a good day, be lighter.
Write one or two short sentences, at most 140 characters, in plain words. Examples:
- Quiet night. Litware answered: PO 1 ships on Tuesday.
- Stock keeper wants to reorder 7 products and waits for your word. 4 of them are at zero.
- Three Litware orders slipped again. Purchasing watcher has the chase note ready when you are.
- One thing waits for your word, and it can wait until the morning.`,
}

var homeLineMarks = regexp.MustCompile("[\"`*_#]")

func cleanHomeLine(raw string) string {
	s := jsTrim(jsWhitespaceRun.ReplaceAllString(homeLineMarks.ReplaceAllString(raw, ""), " "))
	return jsTrim(jsSlice(s, homeLineMax))
}

// homeDaypart names the part of the day of a clock, as the home screen does.
func homeDaypart(now time.Time) string {
	switch h := now.Hour(); {
	case h >= 5 && h < 9:
		return "dawn"
	case h >= 9 && h < 17:
		return "day"
	case h >= 17 && h < 21:
		return "dusk"
	}
	return "night"
}

func personNow(now time.Time, zone string) time.Time {
	if realZone(zone) {
		if loc, err := time.LoadLocation(zone); err == nil {
			return now.In(loc)
		}
	}
	return now.UTC()
}

// homeBasis names the state that a home line is written for: the day and the
// part of the day of the person, and what each bot last did.
func homeBasis(now time.Time, bots []botSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", now.Format("2006-01-02"), homeDaypart(now))
	for _, bot := range bots {
		last := ""
		if bot.LastMessageAt != nil {
			last = *bot.LastMessageAt
		}
		fmt.Fprintf(&b, "|%s %s %t %t %t", bot.ID, last, bot.NeedsYou, bot.Unread, bot.LastRunFailed)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:12])
}

func homeBotState(bot botSummary) string {
	switch {
	case bot.NeedsYou:
		return "a decision waits for the person"
	case bot.Running:
		return "at work now"
	case bot.Unread:
		return "the person has not read its latest report"
	case bot.LastRunFailed:
		return "its last run failed"
	}
	return "no decision waits on a card, and the person has read its latest report"
}

type homeLineInput struct {
	OrgID, Person, Clock, Coworkers, PersonMessages string
}

func (a *API) writeHomeLine(ctx context.Context, in homeLineInput) (string, error) {
	values := map[string]any{"clock": in.Clock, "coworkers": in.Coworkers}
	if in.Person != "" {
		values["person"] = in.Person
	}
	if in.PersonMessages != "" {
		values["personMessages"] = in.PersonMessages
	}
	res, err := a.hostCalls().Generate(ctx, in.OrgID, "home_line", homeLineProgram, values)
	if err != nil {
		return "", err
	}
	return jsValueString(res.Outputs["line"]), nil
}

// homeLineInputFor reads what the writer of a home line needs: the latest
// report of each bot and the latest messages of the person.
func (a *API) homeLineInputFor(ctx context.Context, act actor, bots []botSummary, now time.Time, zone string) (homeLineInput, error) {
	in := homeLineInput{OrgID: act.OrgID, Clock: personClock(now, zone)}
	person, _, err := a.botPromptNames(ctx, act.OrgID, act.UserID)
	if err != nil {
		return in, err
	}
	if first, _, _ := strings.Cut(jsTrim(person), " "); first != "" && !strings.Contains(first, "@") {
		in.Person = first
	}
	stamp := func(t time.Time) string { return personNow(t, zone).Format("Mon 15:04") }
	rows, err := a.DB.Query(ctx, `select b.id::text,
			coalesce((select left(m.content, $3) from work_message m where m.thread_id = b.thread_id and m.role = 'assistant'
				order by m.created_at desc limit 1), ''),
			(select max(m.created_at) from work_message m where m.thread_id = b.thread_id and m.role = 'assistant'),
			(select max(m.created_at) from work_message m where m.thread_id = b.thread_id and m.role = 'user')
		from bot b where b.org_id = $1 and b.owner_user_id = $2`, act.OrgID, act.UserID, homeReportMax)
	if err != nil {
		return in, err
	}
	reports := map[string]string{}
	for rows.Next() {
		var id, text string
		var at, answered *time.Time
		if err := rows.Scan(&id, &text, &at, &answered); err != nil {
			rows.Close()
			return in, err
		}
		if text = plainLine(text); text != "" && at != nil {
			reply := "the person has written nothing since this report"
			if answered != nil && answered.After(*at) {
				reply = "the person wrote after this report"
			}
			reports[id] = "latest report, " + stamp(*at) + " (" + reply + "): " + text
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}
	var blocks []string
	for _, bot := range bots {
		block := bot.Name + " (" + homeBotState(bot) + ")"
		if report := reports[bot.ID]; report != "" {
			block += "\n" + report
		}
		blocks = append(blocks, block)
	}
	in.Coworkers = strings.Join(blocks, "\n\n")

	said, err := a.DB.Query(ctx, `select left(m.content, $3), m.created_at from work_message m
		join bot b on b.thread_id = m.thread_id
		where b.org_id = $1 and b.owner_user_id = $2 and m.role = 'user' and not m.from_form
		order by m.created_at desc limit $4`, act.OrgID, act.UserID, homeMessageMax, homeMessages)
	if err != nil {
		return in, err
	}
	defer said.Close()
	var lines []string
	for said.Next() {
		var text string
		var at time.Time
		if err := said.Scan(&text, &at); err != nil {
			return in, err
		}
		if text = jsTrim(jsWhitespaceRun.ReplaceAllString(text, " ")); text != "" {
			lines = append(lines, "- "+stamp(at)+": "+text)
		}
	}
	in.PersonMessages = strings.Join(lines, "\n")
	return in, said.Err()
}

// homeLine is GET /api/v1/bots/home-line: the line that greets the person on
// the home screen. When the state of the day changed since the stored line,
// the answer is pending and the line is written in the background; a "bots"
// event tells the client to read it again.
func (a *API) homeLine(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	bots, err := a.listBots(ctx, act)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !slices.ContainsFunc(bots, func(b botSummary) bool { return b.LastMessageAt != nil }) {
		sendJSON(w, http.StatusOK, map[string]any{"line": "", "pending": false})
		return
	}
	zone, err := a.personZone(ctx, act.OrgID, act.UserID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	now := time.Now()
	basis := homeBasis(personNow(now, zone), bots)
	var stored, line string
	var started time.Time
	if err := noRows(a.DB.QueryRow(ctx, `select basis, line, started_at from person_home_line where org_id = $1 and user_id = $2`,
		act.OrgID, act.UserID).Scan(&stored, &line, &started)); err != nil {
		a.fail(w, r, err)
		return
	}
	if stored == basis && line != "" {
		sendJSON(w, http.StatusOK, map[string]any{"line": line, "pending": false})
		return
	}
	if stored != basis || now.Sub(started) > homeLineWait {
		tag, err := a.DB.Exec(ctx, `insert into person_home_line (org_id, user_id, basis) values ($1, $2, $3)
			on conflict (org_id, user_id) do update set basis = $3, line = '', started_at = now()
			where person_home_line.basis <> $3 or person_home_line.started_at < now() - make_interval(secs => $4)`,
			act.OrgID, act.UserID, basis, homeLineWait.Seconds())
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if tag.RowsAffected() == 1 {
			go a.fillHomeLine(context.WithoutCancel(ctx), act, bots, now, zone, basis)
		}
	}
	sendJSON(w, http.StatusOK, map[string]any{"line": "", "pending": true})
}

func (a *API) fillHomeLine(ctx context.Context, act actor, bots []botSummary, now time.Time, zone, basis string) {
	ctx, cancel := context.WithTimeout(ctx, homeLineTimeout)
	defer cancel()
	in, err := a.homeLineInputFor(ctx, act, bots, now, zone)
	if err == nil {
		var raw string
		if raw, err = a.writeHomeLine(ctx, in); err == nil {
			if line := cleanHomeLine(raw); line != "" {
				_, err = a.DB.Exec(ctx, `update person_home_line set line = $4 where org_id = $1 and user_id = $2 and basis = $3`,
					act.OrgID, act.UserID, basis, line)
				if err == nil {
					a.notifyPerson(ctx, act.OrgID, act.UserID, "bots")
				}
			}
		}
	}
	if err != nil {
		log.Printf("[home-line] no line was written: %v", err)
	}
}
