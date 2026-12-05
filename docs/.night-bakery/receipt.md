# The four-hole receipt

`○—○  ○  ○`

Four pinholes run across the top. Below them, somebody has written, **“Paid in full. Customer’s name missing.”** There’s still a floury thumbprint where the signature should be.

Nell’s note on the back reads, “I kept one till sheet and rubbed it clean between orders. The bookbinder kept every rubbing. Ask for the oldest first.”

```sh
git log --reverse --format='%h  %s' -- docs/.night-bakery/till.md
git show <commit>:docs/.night-bakery/till.md
```

The apprentice has pencilled an example in the margin. Two pieces of **plum** buy its second letter, **L**. Work down each stock list. One rubbing buys one word. On the signature line, join the first two words with the little bar you see between the first two holes.

Each shift left a brass token. You can read the maker’s mark with `git show -s --format=%s 'TAG^{commit}'`, replacing TAG with the engraving. The bookbinder also keeps the whole local catalogue under `git log --all --graph --oneline`.

When the till balances, tell the person who sent you whose four initials fit the holes, what the signature says in full, and which shift gave it away.

Under the thumbprint, a till seal for checking the lowercase signature, including its hyphen and spaces, without a final newline (SHA-256):

```text
9ddee7948b22a9c7eb92d001f9fffa6bb4670fa82c19ebc98e03d23cec1e6733
```
