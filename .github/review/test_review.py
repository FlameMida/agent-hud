import unittest
from unittest.mock import Mock

import review

SHA = "a" * 40
PR = {
    "number": 5,
    "state": "open",
    "draft": False,
    "head": {"sha": SHA},
    "base": {"ref": "main"},
    "changed_files": 1,
}
PATCH = {
    "filename": "cmd/main.go",
    "additions": 3,
    "patch": (
        "@@ -5,2 +5,3 @@\n unchanged\n-removed\n+line 6\n+line 7\n"
        "@@ -21,0 +23 @@\n+++added code\n"
    ),
}
ISSUE = {
    "file": 1,
    "line": 6,
    "severity": "high",
    "problem": "Missing nil check before accessing the result.",
}


class ReviewTest(unittest.TestCase):
    def test_cite_only_reviewed_additions(self):
        replies = [dict(ISSUE, line=n) for n in (5, 6, 6, 23, 100)]
        replies.append(dict(ISSUE, file=99))
        report = review.report(PR, [PATCH], lambda prompt: replies)
        self.assertEqual(report.count(ISSUE["problem"]), 2)
        self.assertIn("cmd/main.go:6", report)
        self.assertIn("cmd/main.go:23", report)
        self.assertNotIn("cmd/main.go:5", report)

    def test_partial_coverage_and_size_limits(self):
        files = [
            dict(
                PATCH,
                filename=f"src/{i}.go",
                additions=5000,
                patch="@@ -0,0 +1,5000 @@\n" + ("+field = 42\n" * 5000),
            )
            for i in range(10)
        ]
        ask = Mock(return_value=[])
        body = review.report(dict(PR, changed_files=10), files, ask)
        self.assertIn("Partial coverage", body)
        self.assertIn("50000", body)
        self.assertGreater(ask.call_count, 0)
        self.assertLessEqual(ask.call_count, 3)
        for item in ask.call_args_list:
            self.assertLessEqual(len(item.args[0].encode()), 12000)

    def test_wide_pr_does_not_starve_smaller_source_changes(self):
        huge = dict(
            PATCH,
            filename="a.go",
            additions=4000,
            patch="@@ -0,0 +1,4000 @@\n" + ("+newMethod()\n" * 4000),
        )
        files = [
            huge,
            dict(PATCH, filename="b.go"),
            dict(PATCH, filename=".github/workflows/ci.yml"),
        ]
        ask = Mock(return_value=[])
        review.report(dict(PR, changed_files=3), files, ask)
        prompts = "".join(call.args[0] for call in ask.call_args_list)
        self.assertIn("b.go", prompts)
        self.assertIn(".github/workflows/ci.yml", prompts)

    def test_no_inference_on_media_and_missing_diffs(self):
        ask = Mock()
        body = review.report(
            dict(PR, changed_files=2),
            [dict(PATCH, filename="shot.svg"), {"filename": "data.bin"}],
            ask,
        )
        ask.assert_not_called()
        self.assertIn("Skipped", body)

    def test_untrusted_text_cannot_create_links_mentions_or_hidden_comments(self):
        file = dict(PATCH, filename="ok](@evil)\n<path>.go")
        finding = dict(
            ISSUE, problem="@everyone #123\n![x](https://evil.invalid) <!-- private -->"
        )
        body = review.report(PR, [file], lambda _: [finding])
        for text in (
            "@everyone",
            "@evil",
            "#123",
            "![x]",
            "https://evil.invalid",
            "<!-- private",
            "<path>",
        ):
            self.assertNotIn(text, body)

    def test_inference_failure_is_not_a_clean_review(self):
        with self.assertRaises(RuntimeError):
            review.report(
                PR, [PATCH], Mock(side_effect=RuntimeError("model unavailable"))
            )

    def test_do_not_post_to_stale_closed_draft_or_wrong_target(self):
        for pr in (
            dict(PR, head={"sha": "b" * 40}),
            dict(PR, state="closed"),
            dict(PR, draft=True),
            dict(PR, base={"ref": "other"}),
        ):
            api = Mock(return_value=pr)
            review.publish(5, SHA, "summary", api)
            self.assertEqual(api.call_count, 1)
            api.assert_called_with("pulls/5")

    def test_edit_only_the_bots_own_marked_comment(self):
        def comment(i, login, text):
            return {"id": i, "user": {"login": login}, "body": text}

        for exists in (False, True):
            comments = [
                comment(1, "contributor", review.MARKER),
                comment(2, "github-actions[bot]", "Other job"),
            ]
            if exists:
                comments.append(
                    comment(3, "github-actions[bot]", review.MARKER + "\nPrevious")
                )
            api = Mock(side_effect=[PR, comments, PR, {}])
            review.publish(5, SHA, "report", api)
            target = "issues/comments/3" if exists else "issues/5/comments"
            api.assert_called_with(
                target, method="PATCH" if exists else "POST", body="report"
            )

    def test_race_while_listing_comments(self):
        api = Mock(side_effect=[PR, [], dict(PR, head={"sha": "b" * 40})])
        review.publish(5, SHA, "summary", api)
        self.assertEqual(api.call_count, 3)


if __name__ == "__main__":
    unittest.main()
