# Pull request review

[Local AI review](../workflows/pr-review.yml) runs on non-draft PRs targeting `main` when they are opened, reopened, updated or marked ready. It updates one advisory comment. Existing CI checks and human review still apply.

To review an older PR or retry an unavailable model, use **Actions → Local AI review → Run workflow**, select `main`, and enter the PR number. Leave **publish** unchecked to see only the run summary. The summary is visible to anyone with access to the Actions run.

## Trust and cost

- The workflow runs only on public repositories with a standard GitHub-hosted Ubuntu runner. [Qwen2.5-Coder 7B Instruct](https://huggingface.co/Qwen/Qwen2.5-Coder-7B-Instruct-GGUF) runs on that machine using [llama.cpp](https://github.com/ggml-org/llama.cpp). No hosted inference endpoint, API key, GPU, persistent cache or paid fallback is configured.
- Each eligible review fetches about 4.7 GB of weights. The download hosts receive requests for the pinned files, not the diff. Both hashes are checked before use. A download or inference error fails the advisory job without posting a clean review.
- `pull_request_target` is privileged. Keep both checkouts pinned to the trusted base commit. Never fetch the contributor's checkout, run their scripts, consume their artifacts, or interpolate event data into shell commands. Only the collector has a read token in the inference job. A separate publisher can update PR comments and checks the current head before writing.
- The model sees up to three batches of 12,000 UTF-8 bytes each. Smaller implementation and workflow patches get priority over tests and docs. Media, generated paths, vendored files, missing patches and long lines may be skipped. Only reported locations that match supplied additions survive validation. A partial review is not a claim about unexamined code.
- AI can miss defects or get details wrong. No model output approves, requests changes or merges PRs. To pause inference, disable **Local AI review** under Actions.

Run `python3 -B -m unittest discover -s .github/review` to check selection, reporting and comment safeguards without network access.

For a preview from the GitHub CLI, replace `123` with the PR number.

```sh
gh workflow run pr-review.yml --ref main -f pr_number=123 -f publish=false
```

## Design references

[Go's bug form](https://github.com/golang/go/blob/master/.github/ISSUE_TEMPLATE/00-bug.yml) separates environment, reproduction and expected behavior. [uv](https://github.com/astral-sh/uv/tree/main/.github/ISSUE_TEMPLATE) provides separate paths for defects and feature requests. [Transformers](https://github.com/huggingface/transformers/blob/main/.github/workflows/ai-review.yml) limits its review workflow's authority. Here, inference runs locally and only the publisher can comment.

For billing assumptions see [GitHub Actions billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions). Use the standard public runner. Changing repository visibility or runner class requires a fresh cost check.
