import { describe, expect, it } from 'vitest'
import { planRange, rangeParams } from './recordRange'

const today = '2026-12-01'

describe('planRange', () => {
  it('不設上限的期間：範圍到今天為止，另帶預排', () => {
    expect(planRange({ from: '2026-12-01', to: '2026-12-01' }, today, true)).toEqual({
      from: '2026-12-01',
      to: '2026-12-01',
      upcoming: 'true',
    })
  })

  it('全部：沒有起始日，範圍到今天為止，另帶預排', () => {
    expect(planRange({ from: '', to: '' }, today, true)).toEqual({ to: '2026-12-01', upcoming: 'true' })
  })

  it('已過去的固定期間：照原範圍，不帶預排', () => {
    expect(planRange({ from: '2026-11-01', to: '2026-11-30' }, today, false)).toEqual({
      from: '2026-11-01',
      to: '2026-11-30',
    })
  })

  it('自訂跨過今天：範圍截到今天，預排到結束日', () => {
    expect(planRange({ from: '2026-11-20', to: '2026-12-10' }, today, false)).toEqual({
      from: '2026-11-20',
      to: '2026-12-01',
      upcoming: 'true',
      upcomingTo: '2026-12-10',
    })
  })

  it('自訂結束日為今天：預排上限也是今天', () => {
    expect(planRange({ from: '2026-11-20', to: '2026-12-01' }, today, false)).toEqual({
      from: '2026-11-20',
      to: '2026-12-01',
      upcoming: 'true',
      upcomingTo: '2026-12-01',
    })
  })

  it('自訂整段在未來：只查預排', () => {
    expect(planRange({ from: '2026-12-05', to: '2026-12-10' }, today, false)).toEqual({
      upcoming: 'only',
      upcomingFrom: '2026-12-05',
      upcomingTo: '2026-12-10',
    })
  })

  it('自訂未填結束日：範圍截到今天，預排不設上限', () => {
    expect(planRange({ from: '2026-11-20', to: '' }, today, false)).toEqual({
      from: '2026-11-20',
      to: '2026-12-01',
      upcoming: 'true',
    })
  })

  it('自訂起始日在未來且未填結束日：只查預排，不設上限', () => {
    expect(planRange({ from: '2026-12-05', to: '' }, today, false)).toEqual({
      upcoming: 'only',
      upcomingFrom: '2026-12-05',
    })
  })
})

describe('rangeParams', () => {
  it('轉成後端參數名稱', () => {
    expect(
      rangeParams({ from: '2026-11-20', to: '2026-12-01', upcoming: 'true', upcomingFrom: '2026-12-02', upcomingTo: '2026-12-10' }),
    ).toEqual({
      from: '2026-11-20',
      to: '2026-12-01',
      upcoming: 'true',
      upcoming_from: '2026-12-02',
      upcoming_to: '2026-12-10',
    })
  })

  it('沒有的值不出現', () => {
    expect(rangeParams({ upcoming: 'only', upcomingFrom: '2026-12-05', upcomingTo: '2026-12-10' })).toEqual({
      upcoming: 'only',
      upcoming_from: '2026-12-05',
      upcoming_to: '2026-12-10',
    })
    expect(rangeParams({ from: '', to: '2026-12-01' })).toEqual({ to: '2026-12-01' })
    expect(rangeParams({})).toEqual({})
  })
})
