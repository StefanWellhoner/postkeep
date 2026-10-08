# Contributing to Postkeep

Thanks for your interest in Postkeep. This guide covers the two rules every contribution must follow.

## Developer Certificate of Origin (DCO)

Postkeep uses the [Developer Certificate of Origin](https://developercertificate.org/) instead of a contributor licence agreement. By signing off a commit, you certify that you wrote the change, or otherwise have the right to submit it under the project's [MIT licence](LICENSE).

Every commit must carry a `Signed-off-by` line with your real name and an email address you can be reached at:

```
Signed-off-by: Jane Developer <jane@example.com>
```

Git adds it for you when you commit with `-s`:

```sh
git commit -s -m "Describe your change"
```

Forgot to sign off? Fix the last commit with `git commit --amend -s --no-edit`, or several commits with `git rebase --signoff <base>`, then push your branch again.

Pull requests with unsigned commits can't be merged.

## Clean room

Postkeep is an independent, clean-room project. When contributing:

- Don't copy, translate or paraphrase source code, database schema, UI layout or documentation from River, River Pro or River UI, even where their licence would allow it.
- Don't install, subscribe to or read the code of River Pro.
- Work from public, high-level descriptions and general patterns, and write everything in your own words.
- If a design was influenced by a public source, mention it (with a link) in your pull request description.

## Pull requests

- Keep pull requests small and focused, ideally one ticket per branch.
- Include tests for behaviour changes.
- Make sure `go vet` and `go test ./...` pass before opening the pull request.
