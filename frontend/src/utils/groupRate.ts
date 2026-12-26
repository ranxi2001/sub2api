// Match the precision used for the displayed time-of-day multiplier.
export function hasRateDiscount(base?: number, effective?: number | null): boolean {
  return base != null && effective != null &&
    Number(effective.toPrecision(12)) < Number(base.toPrecision(12))
}
