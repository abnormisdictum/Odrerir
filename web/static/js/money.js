// Money in the interface. Amounts come from the server as whole numbers of
// the currency's minor unit (cents), with an ISO 4217 code; they are only
// turned into decimals for display and for typing.

// Currencies whose minor unit is not hundredths (as on the server).
const EXP = {
  BIF: 0, CLP: 0, DJF: 0, GNF: 0, ISK: 0, JPY: 0, KMF: 0, KRW: 0, PYG: 0, RWF: 0, UGX: 0, VND: 0, VUV: 0, XAF: 0, XOF: 0, XPF: 0,
  BHD: 3, IQD: 3, JOD: 3, KWD: 3, LYD: 3, OMR: 3, TND: 3,
};
export const exponent = (cur) => EXP[cur] ?? 2;

// decimal writes minor units as a plain decimal, such as "12.30".
export function decimal(minor, cur) {
  const e = exponent(cur);
  const neg = minor < 0;
  let s = String(Math.abs(minor)).padStart(e + 1, "0");
  if (e) s = s.slice(0, -e) + "." + s.slice(-e);
  return (neg ? "-" : "") + s;
}

// fmt shows an amount with its currency, the way this browser writes money.
export function fmt(minor, cur) {
  if (!cur) return String(minor);
  const e = exponent(cur);
  try {
    return new Intl.NumberFormat(undefined, { style: "currency", currency: cur, minimumFractionDigits: e, maximumFractionDigits: e })
      .format(minor / 10 ** e);
  } catch {
    return `${decimal(minor, cur)} ${cur}`;
  }
}

// feeOn works out the platform fee on a price, as the server does
// (a percentage rounds half up to the nearest minor unit).
export function feeOn(fee, price) {
  if (fee?.mode === "percent") return Number((BigInt(price) * BigInt(fee.basis_points) + 5000n) / 10000n);
  if (fee?.mode === "flat") return fee.flat;
  return 0;
}

// feeText describes the platform fee rule.
export function feeText(fee, cur) {
  if (fee?.mode === "percent") return `${fee.basis_points / 100}% platform fee`;
  if (fee?.mode === "flat") return `${fmt(fee.flat, cur)} platform fee`;
  return "no platform fee";
}

// parseDecimal reads a typed amount into minor units, or null.
export function parseDecimal(text, cur) {
  const m = /^\s*(\d{0,13})(?:\.(\d*))?\s*$/.exec(text || "");
  const e = exponent(cur);
  if (!m || (!m[1] && !m[2]) || (m[2] || "").length > e) return null;
  return Number((m[1] || "0") + (m[2] || "").padEnd(e, "0"));
}

export const ORDER_STATUS = {
  pending: ["Waiting for payment", ""],
  paid: ["Paid", "ok"],
  failed: ["Not paid", "off"],
  refunding: ["Refunding", ""],
  refunded: ["Refunded", ""],
  attention: ["Needs attention", "off"],
};
