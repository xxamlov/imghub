# Privacy Policy

**Effective Date: December 25, 2026** · **Operator: redtea.top** · **Contact: service@redtea.top**

## 1. Scope

1.1 This Policy explains how redtea.top collects, uses, stores, and protects personal information when operating `imghub.redtea.top`, and applies to the Service's Web pages, workbench, and MCP interface.
1.2 The Service is a self-hostable open-source application. If you deploy the software on your own server, you act as the data controller for that instance and determine its data handling practices; this Policy does not apply to your self-hosted instance, and you should assess and fulfill your own compliance obligations.
1.3 By using the Service, you acknowledge that you have read and agree to this Policy. If you do not agree, please stop using the Service.

## 2. Information We Collect

2.1 **Account and authentication data**: system username, email address, password stored as a bcrypt hash (never in plain text), MCP Bearer Token, account status, and role flags.
2.2 **Third-party credentials and configuration you provide**: GitHub personal access tokens (PATs), GitHub account names, repository URLs and branches, CDN base URL, proxy settings and credentials, and conversion / thumbnail preferences. These are stored in the operator's local SQLite database and are not returned in plain text through the Web UI or MCP interfaces. Access control for the database file is the operator's responsibility, and you should grant your PAT only the minimum necessary permissions.
2.3 **Uploaded content and local index**: uploaded files are stored in the GitHub repositories you register. The local SQLite database records SHA-256 hashes, repository paths, file sizes, CDN URLs, upload strategies, upload and conversion history, and activity logs to display results, deduplicate files, and assist troubleshooting.
2.4 **Email verification data**: if email registration or code login is enabled, we collect your email address and store a short-lived hash of the 6-digit verification code (valid for 5 minutes, single-use, with a limited number of failed attempts). Verification emails are sent through an oqumail-compatible mail API.
2.5 **Technical logs**: to maintain security and diagnose issues, the server may record access time, IP address, HTTP method, request path, User-Agent, and response status. Such logs are used only for security auditing and operations, not for profiling or advertising.
2.6 **First-party anonymous analytics**: to measure promotional performance, we may record a randomly generated anonymous visitor cookie, first-touch attribution and UTM parameters, visited pages, language preference, and predefined interaction events (such as clicking the upload CTA, opening MCP docs, completing sign-up, or uploading a file). These records do not include IP addresses, email addresses, filenames, GitHub PATs, or MCP tokens, are not linked to system accounts, and are visible only to administrators in aggregate. You can clear your browser cookies at any time to opt out.

## 3. Purposes of Processing

We process the above information solely to:
(1) create, authenticate, and maintain system accounts and provide password and email-code login;
(2) execute your instructions for repository operations, file uploads, format conversion, thumbnail generation, and CDN link generation;
(3) display upload / conversion history and activity logs, enforce MCP token authentication, and isolate data per system account;
(4) deliver verification codes and test emails initiated by an administrator;
(5) prevent abuse, troubleshoot, and comply with legal obligations.
(6) measuring promotional performance through first-party, aggregated anonymous analytics accessible only to administrators;
We do not use personal information for automated decision-making, profiling, targeted advertising, or third-party analytics / tracking scripts.

## 4. Third Parties and Cross-Border Transfers

4.1 To deliver the Service, we interact with the following third parties:
- **GitHub**: acts as the actual storage provider for your files and receives your PAT and the file operations authorized by it;
- **jsDelivr and similar CDNs**: receive requests to deliver publicly accessible files;
- **oqumail-compatible mail service**: when email features are enabled, receives the recipient address and verification / test email content;
- **Public frontend script CDNs**: when the administrator enables client-side format processing and the browser needs to decode special formats such as HEIC, the page loads an open-source decoder on demand from public free CDNs such as jsDelivr or unpkg. Standard WebP / JPG conversion and thumbnail generation use the browser's native Canvas API and require no external script. Such on-demand requests may expose your IP address and User-Agent to the CDN, but no file contents, email addresses, or tokens are sent to it.
4.2 These providers may be located outside mainland China, and their processing is governed by their own privacy policies and terms. By uploading content or submitting an email address, you acknowledge and consent to the sharing and cross-border transfers necessary to provide the Service.
4.3 We do not sell or rent personal information to third parties for marketing purposes.

## 5. Storage, Retention, and Deletion

5.1 Account details, configuration, and upload indexes are stored in the operator's local SQLite database; file bodies are stored in the GitHub repositories you control.
5.2 You may update account details, delete local upload indexes, or delete your system account in the workbench. We will remove the corresponding records from the local database, while server logs may be retained for a reasonable period for security auditing before deletion or anonymization.
5.3 Please note that the Service cannot guarantee removal of GitHub commit history, copies cached by other users, or CDN edge caches. You should delete files from the remote repository yourself and refresh CDN caches where needed.

## 6. Security

6.1 We apply reasonable technical and organizational safeguards, including bcrypt password hashing, HttpOnly / SameSite=Lax session cookies, token validation, per-account data isolation, and least-privilege configuration.
6.2 No internet transmission or third-party storage is absolutely secure. You should safeguard your password, PAT, and MCP Token and avoid signing in from untrusted devices or networks. Where legally required, we will notify you of incidents affecting your personal information.

## 7. Your Rights

Subject to applicable law, you may access, correct, supplement, or delete personal information relating to you, withdraw consent, close your account, or raise inquiries and complaints about this Policy. You may use the account settings in the workbench or contact `service@redtea.top`. We will verify your identity and respond within 15 business days, unless a different statutory period applies.

## 8. Children

The Service is not directed to children under 14. If we learn that we have collected personal information from a child without parental consent, we will delete it promptly. Please contact `service@redtea.top` if you believe this has occurred.

## 9. Updates and Contact

9.1 We may update this Policy to reflect functional or legal changes. The updated version will be published on the Service with its effective date, and continued use constitutes acceptance.
9.2 Privacy inquiries, complaints, and rights requests may be sent to `service@redtea.top`.

> Related documents: [Terms of Service](/terms) · [Disclaimer](/disclaimer)
