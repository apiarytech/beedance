/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v2.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package transpiler

// powHelper is object.Pow, the power of every engine, for the Go the
// transpiler generates: iecPow for a ** b, iecEXPT for EXPT. It is Go's
// portable math.Pow, Exp and Log (Copyright 2009 The Go Authors, BSD
// licence; from FreeBSD's e_exp.c and e_log.c, Copyright (C) 1993 by Sun
// Microsystems, Inc.), with every product rounded, so a transpiled program
// gives the same bits as the VM on every processor. TestPowHelper holds it
// to object/pow.go.
const powHelper = `
// iecPow is beedance's object.Pow: Go's portable math.Pow (Copyright 2009
// The Go Authors, BSD licence; Exp and Log from FreeBSD's e_exp.c and
// e_log.c, Copyright (C) 1993 by Sun Microsystems, Inc.), every product
// rounded, the same bits on every processor.
func iecPow(x, y float64) float64 {
	switch {
	case y == 0 || x == 1:
		return 1
	case y == 1:
		return x
	case gomath.IsNaN(x) || gomath.IsNaN(y):
		return gomath.NaN()
	case x == 0:
		switch {
		case y < 0:
			if gomath.Signbit(x) && iecPowOddInt(y) {
				return gomath.Inf(-1)
			}
			return gomath.Inf(1)
		case y > 0:
			if gomath.Signbit(x) && iecPowOddInt(y) {
				return x
			}
			return 0
		}
	case gomath.IsInf(y, 0):
		switch {
		case x == -1:
			return 1
		case (gomath.Abs(x) < 1) == gomath.IsInf(y, 1):
			return 0
		default:
			return gomath.Inf(1)
		}
	case gomath.IsInf(x, 0):
		if gomath.IsInf(x, -1) {
			return iecPow(1/x, -y) // iecPow(-0, -y)
		}
		switch {
		case y < 0:
			return 0
		case y > 0:
			return gomath.Inf(1)
		}
	case y == 0.5:
		return gomath.Sqrt(x)
	case y == -0.5:
		return 1 / gomath.Sqrt(x)
	}

	yi, yf := gomath.Modf(gomath.Abs(y))
	if yf != 0 && x < 0 {
		return gomath.NaN()
	}
	if yi >= 1<<63 {
		// yi is a large even integer: overflow or underflow to 0 for every
		// x but -1 (x == 1 is above).
		switch {
		case x == -1:
			return 1
		case (gomath.Abs(x) < 1) == (y > 0):
			return 0
		default:
			return gomath.Inf(1)
		}
	}

	// The answer is a1 * 2**ae.
	a1 := 1.0
	ae := 0

	// a1 *= x**yf
	if yf != 0 {
		if yf > 0.5 {
			yf--
			yi++
		}
		a1 = iecPowExp(float64(yf * iecPowLog(x)))
	}

	// a1 *= x**yi, by successive squarings of x, the powers of two
	// gathered in ae.
	x1, xe := gomath.Frexp(x)
	for i := int64(yi); i != 0; i >>= 1 {
		if xe < -1<<12 || 1<<12 < xe {
			// xe would overflow the shift below; ae is already past what
			// a float64 holds, so Ldexp gives 0 or Inf.
			ae += xe
			break
		}
		if i&1 == 1 {
			a1 = float64(a1 * x1)
			ae += xe
		}
		x1 = float64(x1 * x1)
		xe <<= 1
		if x1 < .5 {
			x1 += x1
			xe--
		}
	}

	// With y < 0 the answer is 1 / (a1 * 2**ae).
	if y < 0 {
		a1 = 1 / a1
		ae = -ae
	}
	return gomath.Ldexp(a1, ae)
}

// iecPowOddInt reports whether x is an odd integer.
func iecPowOddInt(x float64) bool {
	if gomath.Abs(x) >= 1<<53 {
		// Every float64 this large is an even integer.
		return false
	}
	xi, xf := gomath.Modf(x)
	return xf == 0 && int64(xi)&1 == 1
}

// iecPowExp is the portable code of Go's Exp, every product rounded.
func iecPowExp(x float64) float64 {
	const (
		Ln2Hi = 6.93147180369123816490e-01
		Ln2Lo = 1.90821492927058770002e-10
		Log2e = 1.44269504088896338700e+00

		Overflow  = 7.09782712893383973096e+02
		Underflow = -7.45133219101941108420e+02
		NearZero  = 1.0 / (1 << 28) // 2**-28

		P1 = 1.66666666666666657415e-01  /* 0x3FC55555; 0x55555555 */
		P2 = -2.77777777770155933842e-03 /* 0xBF66C16C; 0x16BEBD93 */
		P3 = 6.61375632143793436117e-05  /* 0x3F11566A; 0xAF25DE2C */
		P4 = -1.65339022054652515390e-06 /* 0xBEBBBD41; 0xC5D26BF1 */
		P5 = 4.13813679705723846039e-08  /* 0x3E663769; 0x72BEA4D0 */
	)

	switch {
	case gomath.IsNaN(x):
		return x
	case x > Overflow: // and +Inf
		return gomath.Inf(1)
	case x < Underflow: // and -Inf
		return 0
	case -NearZero < x && x < NearZero:
		return 1 + x
	}

	// Reduce: x = k*ln2 + r, r = hi - lo for extra precision.
	var k int
	switch {
	case x < 0:
		k = int(float64(Log2e*x) - 0.5)
	case x > 0:
		k = int(float64(Log2e*x) + 0.5)
	}
	hi := x - float64(float64(k)*Ln2Hi)
	lo := float64(float64(k) * Ln2Lo)

	r := hi - lo
	t := float64(r * r)
	p := P4 + float64(t*P5)
	p = P3 + float64(t*p)
	p = P2 + float64(t*p)
	p = P1 + float64(t*p)
	c := r - float64(t*p)
	y := 1 - ((lo - float64(r*c)/(2-c)) - hi)
	return gomath.Ldexp(y, k)
}

// iecPowLog is the portable code of Go's Log, every product rounded.
func iecPowLog(x float64) float64 {
	const (
		Ln2Hi = 6.93147180369123816490e-01 /* 3fe62e42 fee00000 */
		Ln2Lo = 1.90821492927058770002e-10 /* 3dea39ef 35793c76 */
		L1    = 6.666666666666735130e-01   /* 3FE55555 55555593 */
		L2    = 3.999999999940941908e-01   /* 3FD99999 9997FA04 */
		L3    = 2.857142874366239149e-01   /* 3FD24924 94229359 */
		L4    = 2.222219843214978396e-01   /* 3FCC71C5 1D8E78AF */
		L5    = 1.818357216161805012e-01   /* 3FC74664 96CB03DE */
		L6    = 1.531383769920937332e-01   /* 3FC39A09 D078C69F */
		L7    = 1.479819860511658591e-01   /* 3FC2F112 DF3E5244 */
	)

	switch {
	case gomath.IsNaN(x) || gomath.IsInf(x, 1):
		return x
	case x < 0:
		return gomath.NaN()
	case x == 0:
		return gomath.Inf(-1)
	}

	// Reduce: x = 2**k * (1+f), sqrt(2)/2 <= 1+f < sqrt(2).
	f1, ki := gomath.Frexp(x)
	if f1 < gomath.Sqrt2/2 {
		f1 *= 2
		ki--
	}
	f := f1 - 1
	k := float64(ki)

	s := f / (2 + f)
	s2 := float64(s * s)
	s4 := float64(s2 * s2)
	a := L5 + float64(s4*L7)
	a = L3 + float64(s4*a)
	a = L1 + float64(s4*a)
	t1 := float64(s2 * a)
	b := L4 + float64(s4*L6)
	b = L2 + float64(s4*b)
	t2 := float64(s4 * b)
	R := t1 + t2
	hfsq := float64(float64(0.5*f) * f)
	return float64(k*Ln2Hi) - ((hfsq - (float64(s*(hfsq+R)) + float64(k*Ln2Lo))) - f)
}

// iecEXPT is EXPT: base ** exponent, of the base's type.
func iecEXPT[T1, T2 iec.ANY_REAL](base T1, exponent T2) T1 {
	return T1(iecPow(float64(base), float64(exponent)))
}
`
