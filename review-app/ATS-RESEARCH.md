# How the résumé optimizer compares a draft with a posting

Research checked December 3, 2026.

## Which systems matter

Jobscan inspected the career pages of the 2026 Fortune 500. Workday appeared at over 40% of those companies and SAP SuccessFactors at 12%. In a separate sample of over 13,000 employers detected through Jobscan’s scanner, Greenhouse led at 19%, followed by Workday, Lever and iCIMS. Those samples cover different employers and do not establish overall market share. Oracle Taleo is also represented in the Fortune 500 study. [Jobscan’s original study and methodology](https://www.jobscan.co/blog/fortune-500-use-applicant-tracking-systems/)

## What the vendors document

| Product | Documented behavior | Implication for reviewing a draft |
| --- | --- | --- |
| Workday HiredScore Spotlight | Workday describes an opt-in enhancement that evaluates screenable qualifications individually using a parsed résumé. Basic and preferred qualifications play different roles. | Check each required and preferred qualification separately and locate the evidence for each. [Workday release notes](https://doc.workday.com/hiredscore/en-us/workday-hiredscore/hiredscore-release-notes/2026/august/wednesday--5th-august.html) |
| SAP SuccessFactors Recruiting | Candidate search can query résumé text and profile fields. SAP describes criteria coverage, frequency, stemming and term proximity among its relevance signals. | Check breadth of coverage and write meaningful phrases together when accurate. Repeating a term earns no extra credit in the tracker. [SAP search logic](https://userapps.support.sap.com/sap/support/knowledge/en/0002082085) |
| Greenhouse Recruiting | Talent Filtering supports exact keywords and required or preferred terms. Complex layouts, image-only résumés and contact information in headers can impair parsing. | Surface the posting’s wording separately from equivalent names and check contact details and reading order in the export. [Talent Filtering](https://support.greenhouse.io/hc/en-us/articles/27104809835291-Talent-Filtering) · [Parsing limitations](https://support.greenhouse.io/hc/en-us/articles/200989175-Unsuccessful-resume-parse) |
| Lever | Recruiters can restrict searches to parsed résumé text. Notes and feedback sit outside this search scope. | Show whether wording is in the actual draft or only in the candidate’s profile. [Lever candidate search](https://help.lever.co/s/article/Searching-the-Database-for-Candidates) |
| iCIMS | Its published description of talent matching considers relationships between skills extracted from résumés and job requirements. | An equivalent name can be worth reviewing. Adjacent skills require separate evidence. [iCIMS talent matching overview, p. 7](https://www.icims.com/wp-content/uploads/2021/01/Final-Transform-Recruitment-with-AI-Talent-and-Tech.pdf#page=7) |
| Oracle Taleo Enterprise Edition | Taleo documents both exact-term and broader related-term or conceptual candidate searches. Conceptual search uses blocks of text, including a job description. | Preserve evidence in context and distinguish literal wording from an equivalent term. [Oracle candidate management](https://docs.oracle.com/en/cloud/saas/taleo-enterprise/21c/otrec/candidate-management.html) |

## Using the local review

Open a job’s **Résumé optimizer** to review its base résumé or a selected saved version. **Review an unsaved draft** runs the same checks before saving. The MCP tools `compare_resume` and `save_tailored_resume` return the same requirement evidence. Draft previews are read-only. Existing profile accuracy checks still apply when exporting through the tailoring tool.

The counts use the required and preferred skills recorded on the job, including individual requirements from its job profile. Each distinct requirement counts once in its own group. The tracker checks whole terms, a small list of equivalent technology names, and explicit AND/OR wording. For example, a résumé mentioning Amazon Web Services can support AWS. Knowing JavaScript alone leaves “JavaScript and SQL” partially covered. Quoted lines show where each match came from. Only résumé-enabled profile entries and the candidate’s own headline and summary can suggest material to add.

These are local text checks. Employer configurations, proprietary scoring weights, application questions and recruiter decisions are outside their scope. A keyword or excerpt still needs human judgment about proficiency, years of experience and the meaning of the sentence. A pasted draft also cannot establish how a particular upload will parse. Review the final file and any autofilled application fields.
