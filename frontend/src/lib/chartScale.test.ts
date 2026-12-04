import { describe, expect, it } from 'vitest'
import { axisLabel, niceMax } from './chartScale'

describe('niceMax', () => {
  it.each([
    [1280, 1500],
    [1000, 1000],
    [7, 8],
    [13, 16],
    [0.3, 2],
    [150, 150],
    [151, 200],
    [99, 100],
    [12000, 15000],
    [0.7 * 3, 4], // 浮點誤差：2.0999999999999996
    [0, 0],
    [-5, 0],
  ])('%d → %d', (max, want) => expect(niceMax(max)).toBe(want))
})

describe('axisLabel', () => {
  it.each([
    [0, '0'],
    [750, '750'],
    [7500, '7,500'],
    [10000, '1萬'],
    [15000, '1.5萬'],
    [20000, '2萬'],
    [125000, '12.5萬'],
    [123456, '12.3萬'],
  ])('%d → %s', (v, want) => expect(axisLabel(v)).toBe(want))
})
