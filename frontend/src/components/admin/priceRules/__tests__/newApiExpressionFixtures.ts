export const peakFormula = 'weekday("UTC") >= 1 && weekday("UTC") <= 5 && ((hour("UTC") >= 1 && hour("UTC") < 4) || (hour("UTC") >= 6 && hour("UTC") < 10)) ? tier("peak", p * 2 + cr * 0.04 + c * 8) : tier("off_peak", p * 1 + cr * 0.02 + c * 4)'

export const escapedPeakFormula = String.raw`weekday("UTC") >= 1 && weekday("UTC") <= 5 && ((hour("UTC") >= 1 && hour("UTC") < 4) || (hour("UTC") >= 6 && hour("UTC") < 10)) ? tier("peak", p \* 2 + cr \* 0.04 + c \* 8) : tier("off_peak", p \* 1 + cr \* 0.02 + c \* 4)`

export const peakDraft = `choose(weekday >= 1 && weekday <= 5 && ((hour >= 1 && hour < 4) || (hour >= 6 && hour < 10)),
  label("peak", ((p + img + ai + cc + cc5m + cc30m + cc1h * 1.6 + cc12h * 2) * 2 + (cr + ic + ac) * 0.04 + out * 8) / 1000000),
  label("off_peak", ((p + img + ai + cc + cc5m + cc30m + cc1h * 1.6 + cc12h * 2) * 1 + (cr + ic + ac) * 0.02 + out * 4) / 1000000))`
