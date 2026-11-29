package basic

import "strings"

type Repo interface {
	Create(name string) error
}

type Usecase struct{ repo Repo }

func (u *Usecase) Create(name string) error {
	name = helper(name)
	return u.repo.Create(name)
}

func helper(s string) string {
	return strings.ToUpper(s)
}

type memRepo struct{}

func (memRepo) Create(string) error { return nil }

func run(fn func()) {
	fn()
}

func register(add func(func(string) error), u *Usecase) {
	add(u.Create)
}

func caller() string {
	return helper("x")
}

func longCall() string {
	return helper(strings.Repeat("abcdefghij", 3) + strings.Repeat("klmnopqrst", 3) + "tail-marker-xyz")
}
