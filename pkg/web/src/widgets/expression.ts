// The arithmetic of calculator fields: "120+35.50*2" or "(450-30)/3",
// evaluated exactly (fractions, no floating point).
import { Fraction, toDecimal, trimZeros } from "../lib/decimal";

type Token = { number: Fraction; operator?: undefined } | { operator: string; number?: undefined };

// Tokens: numbers, + - * / ( ). Thousands separators (",") and spaces are
// ignored; ×, ÷, x and the typographic minus/dash are accepted as operators.
function tokenize(source: string): Token[] | null {
  const text = source.replace(/[,\s_]/g, "").replace(/[×xX]/g, "*").replace(/÷/g, "/").replace(/[−–]/g, "-");
  const tokens: Token[] = [];
  let position = 0;
  while (position < text.length) {
    const number = /^(\d+\.?\d*|\.\d+)/.exec(text.slice(position));
    if (number) {
      tokens.push({ number: new Fraction(number[0].replace(/\.$/, "")) }); // "12." is 12
      position += number[0].length;
    } else if ("+-*/()".includes(text[position])) {
      tokens.push({ operator: text[position++] });
    } else {
      return null;
    }
  }
  return tokens;
}

class SyntaxProblem extends Error {}

// Recursive descent: sum = product (("+"|"-") product)*,
// product = factor (("*"|"/") factor)*, factor = ("+"|"-") factor | number | "(" sum ")".
function parse(tokens: Token[]): Fraction {
  let position = 0;
  const next = () => tokens[position]?.operator;
  function factor(): Fraction {
    const token = tokens[position++];
    if (token?.number) return token.number;
    if (token?.operator === "-") return factor().neg();
    if (token?.operator === "+") return factor();
    if (token?.operator !== "(") throw new SyntaxProblem();
    const inner = sum();
    if (tokens[position++]?.operator !== ")") throw new SyntaxProblem();
    return inner;
  }
  function product(): Fraction {
    let value = factor();
    while (next() === "*" || next() === "/") {
      value = tokens[position++].operator === "*" ? value.mul(factor()) : value.div(factor()); // throws on / 0
    }
    return value;
  }
  function sum(): Fraction {
    let value = product();
    while (next() === "+" || next() === "-") {
      value = tokens[position++].operator === "+" ? value.add(product()) : value.sub(product());
    }
    return value;
  }
  const value = sum();
  if (position !== tokens.length) throw new SyntaxProblem();
  return value;
}

/** The value of an expression, or null if it can't be calculated. */
export function evaluate(source: string): Fraction | null {
  const tokens = tokenize(source);
  if (!tokens) return null;
  try { return parse(tokens); } catch (_) { return null; }
}

/** The result as typed into the field: rounded, without trailing zeros ("150", "12.5", "-3.33"). */
export const resultText = (value: Fraction, places: number): string => trimZeros(toDecimal(value, places));

/** Whether the text is more than a plain (optionally signed) number. */
export function isExpression(source: string): boolean {
  const text = source.trim();
  return text !== "" && !/^[-+−]?\s*[\d,]*\.?\d*$/.test(text);
}
