package main

import "math"

// Column-vector convention throughout (v' = M v). The ANM's row-vector L = Rx*Ry*Rz is the
// transpose, i.e. column-form Rz*Ry*Rx — see toEuler/fromEuler.

type Vec [3]float64
type Quat struct{ X, Y, Z, W float64 }

var QIdent = Quat{0, 0, 0, 1}

func (a Vec) Add(b Vec) Vec     { return Vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a Vec) Sub(b Vec) Vec     { return Vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a Vec) Mul(s float64) Vec { return Vec{a[0] * s, a[1] * s, a[2] * s} }
func (a Vec) Dot(b Vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a Vec) Len() float64      { return math.Sqrt(a.Dot(a)) }
func (a Vec) Cross(b Vec) Vec {
	return Vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a Vec) Unit() Vec {
	l := a.Len()
	if l == 0 {
		return a
	}
	return a.Mul(1 / l)
}

func (q Quat) Norm() Quat {
	l := math.Sqrt(q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W)
	if l == 0 {
		return QIdent
	}
	return Quat{q.X / l, q.Y / l, q.Z / l, q.W / l}
}
func (q Quat) Conj() Quat { return Quat{-q.X, -q.Y, -q.Z, q.W} }
func (a Quat) Mul(b Quat) Quat {
	return Quat{
		a.W*b.X + a.X*b.W + a.Y*b.Z - a.Z*b.Y,
		a.W*b.Y - a.X*b.Z + a.Y*b.W + a.Z*b.X,
		a.W*b.Z + a.X*b.Y - a.Y*b.X + a.Z*b.W,
		a.W*b.W - a.X*b.X - a.Y*b.Y - a.Z*b.Z,
	}
}
func (q Quat) Rotate(v Vec) Vec {
	p := q.Mul(Quat{v[0], v[1], v[2], 0}).Mul(q.Conj())
	return Vec{p.X, p.Y, p.Z}
}
func (a Quat) Dot(b Quat) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z + a.W*b.W }

func QAxis(ax Vec, ang float64) Quat {
	ax = ax.Unit()
	s := math.Sin(ang / 2)
	return Quat{ax[0] * s, ax[1] * s, ax[2] * s, math.Cos(ang / 2)}
}

// QBetween: shortest rotation taking unit direction a onto b.
func QBetween(a, b Vec) Quat {
	a, b = a.Unit(), b.Unit()
	d := a.Dot(b)
	if d < -0.999999 {
		ax := Vec{1, 0, 0}.Cross(a)
		if ax.Len() < 1e-6 {
			ax = Vec{0, 1, 0}.Cross(a)
		}
		return QAxis(ax, math.Pi)
	}
	c := a.Cross(b)
	return Quat{c[0], c[1], c[2], 1 + d}.Norm()
}

// QFrame: rotation taking (dir0, up0) onto (dir1, up1); up is only used orthogonal to dir.
func QFrame(dir0, up0, dir1, up1 Vec) Quat {
	q1 := QBetween(dir0, dir1)
	u := q1.Rotate(up0)
	d := dir1.Unit()
	u = u.Sub(d.Mul(u.Dot(d)))
	t := up1.Sub(d.Mul(up1.Dot(d)))
	if u.Len() < 1e-9 || t.Len() < 1e-9 {
		return q1
	}
	return QBetween(u, t).Mul(q1)
}

func Slerp(a, b Quat, t float64) Quat {
	d := a.Dot(b)
	if d < 0 {
		b, d = Quat{-b.X, -b.Y, -b.Z, -b.W}, -d
	}
	if d > 0.9995 {
		return Quat{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t, a.Z + (b.Z-a.Z)*t, a.W + (b.W-a.W)*t}.Norm()
	}
	th := math.Acos(d)
	s := math.Sin(th)
	w1, w2 := math.Sin((1-t)*th)/s, math.Sin(t*th)/s
	return Quat{a.X*w1 + b.X*w2, a.Y*w1 + b.Y*w2, a.Z*w1 + b.Z*w2, a.W*w1 + b.W*w2}
}

// QAngle: angle between two rotations, radians.
func QAngle(a, b Quat) float64 {
	return 2 * math.Acos(min(1, math.Abs(a.Dot(b))))
}

// fromEuler: ANM euler (ex,ey,ez) -> rotation, column form Rz*Ry*Rx.
func fromEuler(ex, ey, ez float64) Quat {
	return QAxis(Vec{0, 0, 1}, ez).Mul(QAxis(Vec{0, 1, 0}, ey)).Mul(QAxis(Vec{1, 0, 0}, ex))
}

// toEuler: inverse of fromEuler.
func toEuler(q Quat) (ex, ey, ez float64) {
	x, y, z, w := q.X, q.Y, q.Z, q.W
	m11 := 1 - 2*(y*y+z*z)
	m21 := 2 * (x*y + z*w)
	m31 := 2 * (x*z - y*w)
	m32 := 2 * (y*z + x*w)
	m33 := 1 - 2*(x*x+y*y)
	m12 := 2 * (x*y - z*w)
	m22 := 1 - 2*(x*x+z*z)
	ey = math.Asin(-min(1, max(-1, m31)))
	if math.Abs(m31) < 0.9999999 {
		ex = math.Atan2(m32, m33)
		ez = math.Atan2(m21, m11)
	} else {
		ex = 0
		ez = math.Atan2(-m12, m22)
	}
	return
}
