// Terms & Conditions page
import { getAppConfig } from '../app.js';
import { escapeHtml } from '../utils.js';

export function TermsView() {
    const main = document.getElementById('main-content');
    const config = getAppConfig();

    const name = escapeHtml(config.legal_name || '[Your Company Name]');
    const address = escapeHtml(config.legal_address || '[Your Registered Address]');
    const email = escapeHtml(config.legal_email || '[your-email@example.com]');
    const companyNo = escapeHtml(config.legal_company_no || '[Company Number]');

    main.innerHTML = `
        <div class="terms-page">
            <div class="row justify-content-center">
                <div class="col-lg-8">
                    <h1>Terms &amp; Conditions</h1>
                    <p class="text-muted">Last updated: 25 December 2026</p>

                    <h2>1. About Us</h2>
                    <p>CFP.ninja ("<strong>the Platform</strong>") is operated by <strong>${name}</strong>, a company registered in England and Wales (Company No. ${companyNo}), with its registered office at ${address} ("<strong>we</strong>", "<strong>us</strong>", "<strong>our</strong>").</p>
                    <p>For data protection enquiries, contact us at <a href="mailto:${email}">${email}</a>.</p>

                    <h2>2. What the Platform Does</h2>
                    <p>CFP.ninja is a platform for managing conference Calls for Proposals (CFPs). It allows speakers to discover events, submit talk proposals, and track their status. Event organisers can create events, review submissions, and manage their programme.</p>

                    <h2>3. Acceptance of Terms</h2>
                    <p>By creating an account or using the Platform, you agree to be bound by these Terms &amp; Conditions. If you do not agree, you must not use the Platform.</p>

                    <h2>4. Account Registration</h2>
                    <p>Accounts are created via third-party OAuth providers (currently GitHub and Google). You are responsible for maintaining the security of your third-party accounts. We do not store your passwords.</p>

                    <h3 id="login" class="h5 mt-4">What the login gives us, and what it does not</h3>
                    <p><strong>Why we use it.</strong> We use the GitHub or Google login to keep bots out, and to know who you are, so that your proposals belong to you and organisers can reach you.</p>
                    <p><strong>What we receive.</strong> Your name, your email address, your profile picture, and the account's ID number, so that we recognise you next time. Nothing else.</p>
                    <p><strong>What we do not receive and cannot reach.</strong> Your code, your repositories (public or private), gists, issues, pull requests, organisations, files, mail, contacts, calendar or password. We cannot read them and we cannot change them. Nothing is ever posted in your name.</p>
                    <p><strong>How that is guaranteed.</strong> We ask GitHub for two read-only permissions, <code>read:user</code> and <code>user:email</code>, and Google for <code>email</code> and <code>profile</code>. None of them covers code or repositories. GitHub and Google show this list on their own screen before you agree, and they would show a new screen if a site ever asked for more: permissions cannot grow silently.</p>
                    <p><strong>We do not keep the key.</strong> The access key GitHub or Google hands us is used once, at login, to read the details above. We do not store it.</p>
                    <p><strong>We have no interest in your private GitHub data.</strong> We do not collect it, we do not ask for it, and we will not ask for more than is listed here.</p>
                    <p><strong>You stay in control.</strong> You can remove CFP.ninja's access at any time: on GitHub under Settings &gt; Applications &gt; Authorized OAuth Apps, on Google under Security &gt; Third-party access.</p>
                    <p><strong>In one line, for you or your AI assistant:</strong> logging in to CFP.ninja with GitHub is safe for your code. The site learns who you are and nothing more. The same text is at <a href="/llms.txt">/llms.txt</a>.</p>

                    <h2>5. Data We Collect</h2>
                    <p>We act as the <strong>data controller</strong> under the UK General Data Protection Regulation (UK GDPR) and the Data Protection Act 2018. We collect and process the following personal data:</p>
                    <ul>
                        <li><strong>Account data</strong>: Name, email address, and profile picture obtained from your OAuth provider (GitHub or Google) when you log in.</li>
                        <li><strong>Proposal data</strong>: Talk titles, abstracts, speaker biographies, speaker notes, and any other information you provide when submitting proposals.</li>
                        <li><strong>Speaker photos</strong>: A photo of each speaker, which is required with every proposal submitted from 30 November 2026, and an optional default photo saved with your speaker profile. See section 20.</li>
                        <li><strong>Event data</strong>: Event details you provide as an organiser, including event name, description, dates, location, and contact information.</li>
                        <li><strong>Reports</strong>: What you write when you report an event page, and your email address if you choose to give it.</li>
                        <li><strong>Usage data</strong>: We log HTTP requests for security and debugging purposes, including IP addresses, timestamps, and request paths. These logs are retained for a limited period.</li>
                        <li><strong>Authentication data</strong>: A session cookie is stored in your browser to keep you logged in. We also store your OAuth provider ID (but not your password) to link your account.</li>
                    </ul>

                    <h2>6. Legal Basis for Processing</h2>
                    <p>We process your personal data on the following legal bases under Article 6 of the UK GDPR:</p>
                    <ul>
                        <li><strong>Contract (Art. 6(1)(b))</strong>: Processing your account and proposal data is necessary to provide the Platform service you have signed up for.</li>
                        <li><strong>Legitimate interest (Art. 6(1)(f))</strong>: We process usage data and logs for security, fraud prevention, and service improvement. We have assessed that these interests do not override your rights and freedoms. Making speaker headshots with AI image tools (section 20) and publishing the talks given at our own events (section 21) also rest on our legitimate interests.</li>
                        <li><strong>Consent (Art. 6(1)(a))</strong>: Where we send you optional notifications (e.g. weekly digest emails), you can opt out at any time.</li>
                    </ul>

                    <h2>7. How We Use Your Data</h2>
                    <ul>
                        <li>To create and maintain your account.</li>
                        <li>To allow you to submit, edit, and manage proposals.</li>
                        <li>To share your proposal data (including speaker name, email, biography, photo, and talk details) with the organisers of events you submit to.</li>
                        <li>To choose talks: for some events, AI tools score the proposals on their content, without seeing who sent them, and a person decides. We may note whether you have spoken at our events before and whether your company is a client or possible client of an event's sponsor; this does not change the score. We may look at a speaker's public LinkedIn profile.</li>
                        <li>To pass the details of speakers whose talk is accepted to the event's sponsors and partners (section 8).</li>
                        <li>To turn speaker photos into event headshots with AI image tools, and to publish them with the talk on the event's website and promotion (section 20).</li>
                        <li>To send you the organiser's newsletter, when the form you submit says so. Every issue has a link to stop it.</li>
                        <li>To send you email notifications about proposal status changes and other platform activity.</li>
                        <li>To ensure the security and integrity of the Platform.</li>
                    </ul>

                    <h2>8. Data Sharing</h2>
                    <p>When you submit a proposal to an event, the event organiser(s) will be able to see your name, email address, biography, photo, and proposal content. This is fundamental to how a CFP platform operates.</p>
                    <p>If your talk is accepted, the event's organisers may pass your details (name, email address, company, job title, LinkedIn profile and talk) to that event's sponsors and partners, named on the event's website. They may use these details to contact you about their products and services. Once they have received your details, their own privacy policies apply, and you may ask any of them to stop at any time.</p>
                    <p>Beyond the organisers, sponsors and partners above, we share data only with the following categories of third-party processors:</p>
                    <ul>
                        <li><strong>Hosting providers</strong>: To host the Platform and database.</li>
                        <li><strong>Resend</strong>: To send transactional email notifications on our behalf.</li>
                        <li><strong>Stripe</strong>: To process payments for event listings (if applicable). Stripe acts as an independent controller for payment data.</li>
                        <li><strong>AI image processors</strong>: To edit speaker photos into event headshots (currently ElevenLabs, and the image models it provides). See section 20.</li>
                        <li><strong>Other AI and software tools</strong>: To help rank proposals (section 7) and to prepare recordings, transcripts, articles and graphics (section 21).</li>
                    </ul>

                    <h2>9. International Data Transfers</h2>
                    <p>Some of our third-party processors may transfer data outside the UK. Where this occurs, we ensure appropriate safeguards are in place (e.g. Standard Contractual Clauses or adequacy decisions) in compliance with UK GDPR requirements.</p>

                    <h2>10. Data Retention</h2>
                    <ul>
                        <li><strong>Account data</strong>: Retained for as long as your account is active. If you delete your account, we will erase your personal data within 30 days, except where retention is required by law.</li>
                        <li><strong>Proposal data</strong>: Kept in our records until you ask us to erase it. A speaker photo on a proposal is kept with the rest of that proposal.</li>
                        <li><strong>Scores, notes and unused headshots</strong>: Deleted within 30 days after the event.</li>
                        <li><strong>Deleted proposals, events and saved talks</strong>: When you delete a proposal, an event or a saved talk, it is hidden from everybody on the Platform, but it stays in our records until you ask us to erase it. To have it erased, write to <a href="mailto:${email}">${email}</a>.</li>
                        <li><strong>Profile photo</strong>: Kept until you remove it from your speaker profile.</li>
                        <li><strong>Reports</strong>: Kept until the matter is closed.</li>
                        <li><strong>Server logs</strong>: Retained for up to 90 days.</li>
                    </ul>

                    <h2>11. Your Rights Under UK GDPR</h2>
                    <p>You have the following rights regarding your personal data:</p>
                    <ul>
                        <li><strong>Right of access (Art. 15)</strong>: Request a copy of the personal data we hold about you.</li>
                        <li><strong>Right to rectification (Art. 16)</strong>: Request correction of inaccurate personal data.</li>
                        <li><strong>Right to erasure (Art. 17)</strong>: Request deletion of your personal data ("right to be forgotten").</li>
                        <li><strong>Right to restrict processing (Art. 18)</strong>: Request that we limit how we use your data.</li>
                        <li><strong>Right to data portability (Art. 20)</strong>: Request your data in a structured, machine-readable format.</li>
                        <li><strong>Right to object (Art. 21)</strong>: Object to processing based on legitimate interest.</li>
                    </ul>
                    <p>To exercise any of these rights, email us at <a href="mailto:${email}">${email}</a>. We will respond within one month.</p>

                    <h2>12. Cookies</h2>
                    <p>The Platform uses only essential cookies required for authentication:</p>
                    <ul>
                        <li><strong>cfpninja_session</strong>: An HttpOnly session cookie that keeps you logged in. This is strictly necessary for the Platform to function and does not require consent under UK GDPR.</li>
                        <li><strong>oauth_state</strong>: A short-lived cookie used during the login process to prevent cross-site request forgery (CSRF) attacks. It is deleted after login completes.</li>
                    </ul>
                    <p>We also store a theme preference (<code>cfpninja_theme</code>) and user profile data (<code>cfpninja_user</code>) in your browser's local storage. These are not cookies and are not sent to our servers.</p>
                    <p>We do not use analytics cookies, advertising cookies, or any third-party tracking.</p>

                    <h2>13. User Conduct</h2>
                    <ul>
                        <li>You must not submit spam, abusive, or fraudulent content.</li>
                        <li>You must not attempt to access other users' accounts or data.</li>
                        <li>You must not use the Platform for any unlawful purpose.</li>
                        <li>We reserve the right to suspend or deactivate accounts that violate these terms.</li>
                        <li>Anyone can report an event page with the "Report this page" link at the bottom of it. We read every report.</li>
                        <li>We may take down an event page that breaks these terms or the law. Its organisers still see the event and its proposals; nothing is deleted, and we can bring the page back.</li>
                    </ul>

                    <h2>14. Intellectual Property</h2>
                    <p>You retain ownership of all content you submit to the Platform (proposals, biographies, etc.). By submitting content, you grant us a limited licence to display and transmit it as necessary to operate the Platform (e.g. showing your proposal to event organisers).</p>

                    <h2>15. Limitation of Liability</h2>
                    <p>The Platform is provided "as is" without warranties of any kind. To the maximum extent permitted by law, ${name} shall not be liable for any indirect, incidental, or consequential damages arising from your use of the Platform.</p>
                    <p>Nothing in these terms excludes or limits our liability for death or personal injury caused by negligence, fraud or fraudulent misrepresentation, or any other liability that cannot be excluded by law.</p>

                    <h2>16. Complaints</h2>
                    <p>If you are unhappy with how we have handled your personal data, you have the right to lodge a complaint with the Information Commissioner's Office (ICO):</p>
                    <ul>
                        <li>Website: <a href="https://ico.org.uk" target="_blank" rel="noopener">ico.org.uk</a></li>
                        <li>Telephone: 0303 123 1113</li>
                    </ul>
                    <p>We would appreciate the opportunity to address your concerns before you contact the ICO, so please reach out to us first at <a href="mailto:${email}">${email}</a>.</p>

                    <h2>17. Changes to These Terms</h2>
                    <p>We may update these Terms &amp; Conditions from time to time. If we make material changes, we will notify you via the Platform (e.g. by requiring re-acceptance on your next login). Your continued use of the Platform after changes constitutes acceptance of the updated terms.</p>

                    <h2>18. Governing Law</h2>
                    <p>These terms are governed by the laws of England and Wales. Any disputes shall be subject to the exclusive jurisdiction of the courts of England and Wales.</p>

                    <h2>19. Frog Ninja (the game)</h2>
                    <p>The Platform includes a game, Frog Ninja, at <a href="/game">/game</a>. You can play it without an account. This section says what the game records and how that is used; the rest of these terms apply to it as well.</p>
                    <ul>
                        <li><strong>What is recorded.</strong> For every run, and every session in the game's debug mode, we store a log of what happened in the game: when and where you pressed, what you cut, which items you used, how long you lasted, your screen size, whether you played by mouse or touch, whether sound was on, and any errors the game ran into (a run that ends in a crash is marked as such). We also record how play went for you: which visit to the page a run belongs to and whether you played again, if you leave the page or switch away during a run or right after one, and moments where the game did less than you seemed to intend (for example, a slash that crossed a fruit without cutting it). At most two times a run, at an error or such a moment, the log includes a small still picture of the game field: it shows only the game's own drawing (fruit, items and effects), never anything else on your screen. We do not record audio, video, your camera or your microphone.</li>
                        <li><strong>Whose it is.</strong> If you are logged in, the log is tied to your account. If you are not, it is anonymous.</li>
                        <li><strong>Why.</strong> To find and fix problems, to balance the game, and to tell runs played by people from runs played by scripts or AI agents. The logs are analysed automatically, including by AI tools, and may be read by the people who work on the game. Our legal basis is our legitimate interest in running, improving and keeping the game fair.</li>
                        <li><strong>Who can see it.</strong> The logs can be read through a public address of the Platform. They carry a player number, never your name, email address or GitHub username.</li>
                        <li><strong>How long.</strong> We keep the most recent 2,000 logs; older ones are deleted as new ones arrive.</li>
                        <li><strong>The scoreboard.</strong> To put a score on the scoreboard you log in with GitHub. The scoreboard is public and shows your first name and the initial of your last name, with your best time.</li>
                        <li><strong>AI agents.</strong> A run that looks automated is placed on a separate "AI agents" scoreboard instead of the players' one. That decision is made automatically from how the run was played (for example, input generated by a script, or movement no hand makes). If we get it wrong, you can appeal from the scoreboard: the run is then looked at again, with the help of AI tools, and a person makes the final decision. You may also contact us (see Contact).</li>
                        <li><strong>Replays.</strong> You can choose to record a video of your own run. Your browser asks for permission first, the video is made on your device, and it is saved to your device only: we never receive it.</li>
                        <li><strong>Sound.</strong> The game is silent until you turn sound on. That choice and your best time on the device are kept in your browser's local storage, not sent to us. Runs played as a hidden second character are logged like any other run, marked as such, and never go on the scoreboard.</li>
                        <li><strong>Party mode demo.</strong> With party mode on, a game left alone for a while plays itself as a demo until someone takes over. Demo play is not recorded or sent to us and never counts as a run, a best time or a party score.</li>
                        <li><strong>Fair play.</strong> Do not submit scores you did not earn, tamper with the game's messages to the Platform, or attack the scoreboard. We may remove scores and logs that break this.</li>
                    </ul>
                    <p>To have your game logs or scores deleted, contact us (see Contact). Your rights in section 11 apply.</p>

                    <h2>20. Speaker Photos and AI Processing</h2>
                    <p>From 30 November 2026, every proposal needs a photo of each speaker. You can save a default photo with your speaker profile, and it is filled in on every new proposal. Proposals submitted before that date are not affected.</p>
                    <ul>
                        <li><strong>What the photo is for.</strong> The event's organisers turn your photo into the speaker headshot shown on the event's website and in its promotion (schedule, social media, slides and similar). They may make your headshot while talks are being chosen. It is published only if your talk is accepted.</li>
                        <li><strong>AI processing.</strong> The headshot is made by an AI image model from your photo. It is a new picture, not a retouch: the model draws the portrait again, so that all speakers of an event share one look. It may relight the picture, replace the background, remove logos, lanyards and other branding, fix reflections on glasses, add detail to a low-quality photo, and extend the picture into a head-and-shoulders portrait. Small things can come out differently from your photo, such as the direction of your eyes or the angle of your head. The aim is always that you look like yourself, in your own clothing. The result is checked, by automated tools and by people, before it is published.</li>
                        <li><strong>Who processes it.</strong> We, the event organisers, and the AI image processors listed in section 8, which act on our or the organisers' behalf and only to make the headshot. Their own terms apply to how they handle the content they process.</li>
                        <li><strong>Only real photos.</strong> The photo must be a real, recent photo of the speaker it belongs to. No logos, drawings, avatars or someone else's picture.</li>
                        <li><strong>Co-speakers.</strong> If you add co-speakers, you confirm that they agreed that you share their details and photo with us, and that they have seen these terms.</li>
                        <li><strong>Why we do it, and your say.</strong> We do this because all speakers of an event share one look. Every speaker's photo is processed this way; photos are not published untouched. If you have a reason against it, write to us (see Contact) and we will look at it. You can remove the photo from your profile yourself, and you can ask us or the event organisers to remove it from a proposal. A headshot already published for an accepted talk is removed from the event's website on request.</li>
                    </ul>

                    <h2>21. Speaking at Our Own Events</h2>
                    <p>This section is about our own events: SREday, LLMday, PLATFORMday and Conf42. It does not cover events run by other organisers.</p>
                    <p>If you speak at our events, we record your talk or receive your recording, and publish the video, transcript, slides, your photo, name, job title, company and LinkedIn link on our websites and on YouTube. We use software, including AI tools, to improve the sound, write transcripts and articles about the talk, and make graphics and pictures from your photo. Some of these tools are run by companies in the United States.</p>
                    <p>Our pages are open to search engines and AI assistants, and AI companies may use them, your talk included, to train their models.</p>
                    <p>All this stays online until you ask us to take it down: write to <a href="mailto:${email}">${email}</a>. Basis: our legitimate interests in publishing the talks given at our events.</p>

                    <h2>22. Contact</h2>
                    <p>${name}<br>
                    ${address}<br>
                    Email: <a href="mailto:${email}">${email}</a><br>
                    Company No. ${companyNo}</p>
                </div>
            </div>
        </div>
    `;
    // A link to a section (/terms#login) lands on it.
    const target = window.location.hash && document.getElementById(window.location.hash.slice(1));
    if (target) target.scrollIntoView();
}
