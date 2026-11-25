FROM node:24-alpine
RUN npm install -g firebase-tools@15.37.0
WORKDIR /app
COPY firebase.json .
EXPOSE 9099
CMD ["firebase", "emulators:start", "--only", "auth", "--project", "demo-keel"]
