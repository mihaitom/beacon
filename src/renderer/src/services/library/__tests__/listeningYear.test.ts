import { describe, expect, it } from 'vitest'
import {
  buildCalendarYear,
  buildYear,
  dayBounds,
  listenedYears,
  playsByHour,
  playsShown,
  streaks,
} from '../listeningYear'

const at = (y: number, m: number, d: number, h = 12): number =>
  new Date(y, m - 1, d, h).getTime() / 1000

describe('streaks', () => {
  const today = new Date(2026, 10, 8, 15)

  it('counts consecutive days ending today', () => {
    const plays = [at(2026, 11, 6), at(2026, 11, 7), at(2026, 11, 8)]
    expect(streaks(plays, today).current).toBe(3)
  })

  it('keeps a streak alive before today has been played', () => {
    expect(streaks([at(2026, 11, 6), at(2026, 11, 7)], today).current).toBe(2)
  })

  it('ends a streak after a whole day without music', () => {
    expect(streaks([at(2026, 11, 5), at(2026, 11, 6)], today).current).toBe(0)
  })

  it('counts a day once however often it was played', () => {
    expect(streaks([at(2026, 11, 8, 9), at(2026, 11, 8, 10)], today).current).toBe(1)
  })

  it('finds the longest run anywhere in the log', () => {
    const plays = [at(2026, 3, 1), at(2026, 3, 2), at(2026, 3, 3), at(2026, 11, 8)]
    expect(streaks(plays, today)).toEqual({ current: 1, longest: 3 })
  })

  // Runs in whatever zone the suite does; in a DST zone this day has 23 hours,
  // which breaks anything counting in milliseconds.
  it('carries across a daylight saving change', () => {
    const plays = [at(2026, 3, 28), at(2026, 3, 29), at(2026, 3, 30)]
    expect(streaks(plays, new Date(2026, 2, 30, 15)).current).toBe(3)
  })

  it('files a play by the local day, not the UTC one', () => {
    const lateEvening = at(2026, 11, 7, 23)
    const earlyMorning = at(2026, 11, 8, 0)
    expect(streaks([lateEvening, earlyMorning], today).current).toBe(2)
  })
})

describe('buildYear', () => {
  // A Sunday, the end of a Monday-based week.
  const sunday = new Date(2026, 10, 8, 12)

  it('ends on the current week with Monday first', () => {
    const year = buildYear([], sunday, 2)
    expect(year).toHaveLength(2)
    expect(year[1]?.days[0]?.date.getDate()).toBe(2)
    expect(year[1]?.days[6]?.date.getDate()).toBe(8)
  })

  it('leaves the days that have not happened yet empty', () => {
    const wednesday = new Date(2026, 10, 4, 12)
    const [week] = buildYear([], wednesday, 1)
    expect(week?.days[2]).not.toBeNull()
    expect(week?.days[3]).toBeNull()
  })

  it('counts plays on their day', () => {
    const [week] = buildYear([at(2026, 11, 3, 8), at(2026, 11, 3, 20)], sunday, 1)
    expect(week?.days[1]?.count).toBe(2)
    expect(week?.days[0]?.level).toBe(0)
  })

  it('does not let one huge day flatten all the others', () => {
    const plays: number[] = []
    for (let day = 1; day <= 30; day++) plays.push(...Array(10).fill(at(2026, 10, day)))
    plays.push(...Array(500).fill(at(2026, 10, 31)))
    const days = buildYear(plays, sunday, 8).flatMap((week) => week.days)
    const ordinary = days.find((day) => day?.count === 10)
    expect(ordinary?.level).toBe(4)
  })

  it('never puts a played day on the empty level', () => {
    const plays = [at(2026, 11, 2)]
    for (let day = 1; day <= 30; day++) plays.push(...Array(100).fill(at(2026, 10, day)))
    const days = buildYear(plays, sunday, 8).flatMap((week) => week.days)
    expect(days.find((day) => day?.count === 1)?.level).toBe(1)
  })

  it('leaves a month without a name when only its last week is shown', () => {
    // The 53 weeks up to 29 November 2026 begin on Monday 24 November 2025.
    const [first, second] = buildYear([], new Date(2026, 10, 29), 53)
    expect(first?.month).toBeNull()
    expect(second?.month).toBe(11)
  })

  it('labels only the week a month opens', () => {
    const year = buildYear([], sunday, 9)
    const months = year.map((week) => week.month).filter((month) => month !== null)
    expect(new Set(months).size).toBe(months.length)
  })
})

describe('playsByHour', () => {
  it('uses the local hour', () => {
    const hours = playsByHour([at(2026, 11, 8, 7), at(2026, 11, 7, 7), at(2026, 11, 8, 23)])
    expect(hours[7]).toBe(2)
    expect(hours[23]).toBe(1)
    expect(hours).toHaveLength(24)
  })
})

describe('dayBounds', () => {
  it('runs from local midnight to the next one', () => {
    const { since, until } = dayBounds(new Date(2026, 10, 8, 15, 30))
    expect(since).toBe(new Date(2026, 10, 8).getTime() / 1000)
    expect(until).toBe(new Date(2026, 10, 9).getTime() / 1000)
  })

  it('keeps a play just before midnight in its own day', () => {
    const { since, until } = dayBounds(new Date(2026, 10, 7))
    const lateEvening = at(2026, 11, 7, 23)
    expect(lateEvening >= since && lateEvening < until).toBe(true)
  })

  // In a DST zone this day is 23 hours long; counting 86400 seconds from
  // midnight would take the first hour of the next one along.
  it('follows the calendar across a daylight saving change', () => {
    const { until } = dayBounds(new Date(2026, 2, 29))
    expect(until).toBe(new Date(2026, 2, 30).getTime() / 1000)
  })
})

describe('buildCalendarYear', () => {
  const today = new Date(2026, 10, 8, 15)
  const shownDays = (weeks: ReturnType<typeof buildCalendarYear>) =>
    weeks.flatMap((week) => week.days).filter((day) => day !== null)

  it('runs from the first of January to the last of December', () => {
    const days = shownDays(buildCalendarYear([], 2019, today))
    expect(days[0]?.date).toEqual(new Date(2019, 0, 1))
    expect(days[days.length - 1]?.date).toEqual(new Date(2019, 11, 31))
    expect(days).toHaveLength(365)
  })

  it('leaves the days of the year before empty and names January first', () => {
    // 1 January 2019 was a Tuesday.
    const [first] = buildCalendarYear([], 2019, today)
    expect(first?.days[0]).toBeNull()
    expect(first?.month).toBe(0)
  })

  it('counts only the plays of that year', () => {
    const plays = [at(2018, 12, 31), at(2019, 3, 4), at(2019, 3, 4), at(2020, 1, 1)]
    const days = shownDays(buildCalendarYear(plays, 2019, today))
    expect(days.reduce((sum, day) => sum + day.count, 0)).toBe(2)
    expect(days.find((day) => day.count > 0)?.date).toEqual(new Date(2019, 2, 4))
  })

  it('keeps the current year as wide as a whole one, its future empty', () => {
    const weeks = buildCalendarYear([], 2026, today)
    const days = shownDays(weeks)
    expect(days[days.length - 1]?.date).toEqual(new Date(2026, 10, 8))
    expect(weeks.length).toBe(buildCalendarYear([], 2025, today).length)
  })
})

describe('listenedYears', () => {
  it('lists each year with a play once, newest first', () => {
    expect(listenedYears([at(2019, 5, 1), at(2024, 1, 1), at(2019, 6, 1)])).toEqual([2024, 2019])
  })
})

describe('playsShown', () => {
  it('keeps the plays inside the days a calendar shows', () => {
    const plays = [at(2018, 12, 31, 23), at(2019, 1, 1, 0), at(2019, 12, 31, 23), at(2020, 1, 1)]
    const weeks = buildCalendarYear(plays, 2019, new Date(2026, 0, 1))
    expect(playsShown(plays, weeks)).toEqual([at(2019, 1, 1, 0), at(2019, 12, 31, 23)])
  })
})
