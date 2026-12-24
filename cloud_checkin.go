package main

import (
	cryptorand "crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"time"
)

const checkinSchema = `
CREATE TABLE IF NOT EXISTS cloud_checkins(
 uid TEXT NOT NULL REFERENCES cloud_users(id),
 day TEXT NOT NULL,
 bonus INTEGER NOT NULL,
 created BIGINT NOT NULL,
 PRIMARY KEY(uid, day)
);
CREATE INDEX IF NOT EXISTS cloud_checkins_uid_created ON cloud_checkins(uid, created);
`

const (
	checkinMinReward = 1
	checkinMaxReward = 10
	beijingOffset    = 8 * 3600
)

func rollCheckinReward() (int, error) {
	n, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(checkinMaxReward-checkinMinReward+1)))
	if err != nil {
		return 0, err
	}
	return int(n.Int64()) + checkinMinReward, nil
}

func beijingTime(now time.Time) time.Time {
	return now.In(time.FixedZone("UTC+8", beijingOffset))
}

func checkinDay(now time.Time) string {
	return beijingTime(now).Format("2006-01-02")
}

func checkinMonthBounds(now time.Time) (string, string) {
	local := beijingTime(now)
	location := time.FixedZone("UTC+8", beijingOffset)
	first := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, location)
	next := first.AddDate(0, 1, 0)
	return first.Format("2006-01-02"), next.Format("2006-01-02")
}

func (g *Gateway) monthCheckinBonus(q rowReader, uid string, now time.Time) (bonus int, days int, err error) {
	first, next := checkinMonthBounds(now)
	today := checkinDay(now)
	err = q.QueryRow(`SELECT COALESCE(SUM(bonus), 0), COUNT(*)
	FROM cloud_checkins WHERE uid=$1 AND day >= $2 AND day < $3 AND day <= $4`, uid, first, next, today).Scan(&bonus, &days)
	return
}

func (g *Gateway) effectiveQuota(q rowReader, u cloudAccount, now time.Time) (int, error) {
	bonus, _, err := g.monthCheckinBonus(q, u.ID, now)
	if err != nil {
		return 0, err
	}
	return u.limits().Quota + bonus, nil
}

type checkinSummaryData struct {
	checkin    result
	bonus      int
	days       int
	todayBonus int
}

func (g *Gateway) loadCheckinSummary(uid string, now time.Time) (checkinSummaryData, error) {
	var out checkinSummaryData
	first, next := checkinMonthBounds(now)
	today := checkinDay(now)
	rows, err := g.db.Query(`SELECT day, bonus FROM cloud_checkins
 WHERE uid=$1 AND day <= $2 ORDER BY day DESC LIMIT 62`, uid, today)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	checked := false
	seen := make(map[string]struct{}, 62)
	for rows.Next() {
		var day string
		var bonus int
		if err = rows.Scan(&day, &bonus); err != nil {
			return out, err
		}
		seen[day] = struct{}{}
		if day == today {
			checked = true
			out.todayBonus = bonus
		}
		if day >= first && day < next {
			out.bonus += bonus
			out.days++
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}

	local := beijingTime(now)
	location := time.FixedZone("UTC+8", beijingOffset)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	if !checked {
		start = start.AddDate(0, 0, -1)
	}
	streak := 0
	for i := 0; i < 62; i++ {
		day := start.AddDate(0, 0, -i).Format("2006-01-02")
		if _, ok := seen[day]; !ok {
			break
		}
		streak++
	}
	out.checkin = result{
		"checked_in":  checked,
		"today":       today,
		"min_reward":  checkinMinReward,
		"max_reward":  checkinMaxReward,
		"today_bonus": out.todayBonus,
		"month_bonus": out.bonus,
		"month_days":  out.days,
		"streak":      streak,
	}
	return out, nil
}

func (g *Gateway) checkinSummary(uid string, now time.Time) (result, error) {
	summary, err := g.loadCheckinSummary(uid, now)
	return summary.checkin, err
}

func decodeCheckinRequest(r *http.Request) error {
	var in map[string]json.RawMessage
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&in); err != nil {
		return err
	}
	if in == nil || len(in) != 0 {
		return errors.New("checkin body must be an empty object")
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("trailing JSON")
		}
		return err
	}
	return nil
}

func (g *Gateway) checkinResponse(uid string, u cloudAccount, now time.Time) (result, error) {
	summary, err := g.loadCheckinSummary(uid, now)
	if err != nil {
		return nil, err
	}
	return result{
		"quota":       u.limits().Quota + summary.bonus,
		"base_quota":  u.limits().Quota,
		"bonus_quota": summary.bonus,
		"checkin":     summary.checkin,
	}, nil
}

func (g *Gateway) cloudCheckin(w http.ResponseWriter, r *http.Request, u cloudAccount) {
	if decodeCheckinRequest(r) != nil {
		respond(w, 400, result{"msg": "请求格式错误"})
		return
	}
	now := g.currentTime()
	if !u.activeAt(now) {
		respond(w, 403, result{"msg": "当前套餐已过期或不可用，无法签到"})
		return
	}

	tx, err := g.db.Begin()
	if err != nil {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE cloud_users SET plan=plan WHERE id=$1 AND disabled=0", u.ID); err != nil {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	locked, err := loadAccount(tx, u.ID)
	now = g.currentTime()
	if err != nil || !locked.activeAt(now) {
		respond(w, 403, result{"msg": "当前套餐已过期或不可用，无法签到"})
		return
	}
	day := checkinDay(now)
	var existingBonus int
	err = tx.QueryRow("SELECT bonus FROM cloud_checkins WHERE uid=$1 AND day=$2", u.ID, day).Scan(&existingBonus)
	if err == nil {
		if err = tx.Rollback(); err != nil {
			respond(w, 500, result{"msg": "签到失败，请稍后重试"})
			return
		}
		data, summaryErr := g.checkinResponse(u.ID, locked, now)
		if summaryErr != nil {
			respond(w, 500, result{"msg": "签到失败，请稍后重试"})
			return
		}
		data["msg"] = "今日已签到，明天再来"
		respond(w, 409, data)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	roll := g.checkinRoll
	if roll == nil {
		roll = rollCheckinReward
	}
	reward, err := roll()
	if err != nil || reward < checkinMinReward || reward > checkinMaxReward {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	var inserted sql.Result
	inserted, err = tx.Exec(`INSERT INTO cloud_checkins(uid, day, bonus, created)
 VALUES($1, $2, $3, $4) ON CONFLICT(uid, day) DO NOTHING`, u.ID, day, reward, now.Unix())
	if err != nil {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	n, err := inserted.RowsAffected()
	if err != nil {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	if n == 0 {
		if err = tx.Rollback(); err != nil {
			respond(w, 500, result{"msg": "签到失败，请稍后重试"})
			return
		}
		data, summaryErr := g.checkinResponse(u.ID, locked, now)
		if summaryErr != nil {
			respond(w, 500, result{"msg": "签到失败，请稍后重试"})
			return
		}
		data["msg"] = "今日已签到，明天再来"
		respond(w, 409, data)
		return
	}
	if n != 1 || tx.Commit() != nil {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	g.audit(u.ID, "checkin", fmt.Sprintf("%s +%d", day, reward))
	data, err := g.checkinResponse(u.ID, locked, now)
	if err != nil {
		respond(w, 500, result{"msg": "签到失败，请稍后重试"})
		return
	}
	data["bonus"] = reward
	data["msg"] = fmt.Sprintf("签到成功，随机获得 %d 单当月订单额度", reward)
	respond(w, 200, data)
}
